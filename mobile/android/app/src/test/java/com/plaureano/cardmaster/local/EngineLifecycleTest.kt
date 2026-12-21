package com.plaureano.cardmaster.local

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class EngineLifecycleTest {
    private class FakeEngine : EngineBackend {
        var currentPort = 0
        var starts = 0
        var stops = 0
        var failure: Exception? = null
        var duringStop: (() -> Unit)? = null
        var serving = true
        var unknown = false
        var closeBeforeFailure = false

        override fun port() = currentPort
        override fun health(port: Int): HealthStatus = when {
            !serving || currentPort != port -> HealthStatus.DEAD
            unknown -> HealthStatus.UNKNOWN
            else -> HealthStatus.HEALTHY
        }
        override fun start(): Int {
            starts++
            currentPort = 8764 + starts
            serving = true
            return currentPort
        }
        override fun stop() {
            stops++
            duringStop?.invoke()
            if (closeBeforeFailure) currentPort = 0
            failure?.let { throw it }
            currentPort = 0
        }
    }

    private val engine = FakeEngine()
    private val queue = ArrayDeque<() -> Unit>()
    private val states = mutableListOf<EngineStatus>()
    private val failures = mutableListOf<Throwable>()
    private val lifecycle: EngineLifecycle = EngineLifecycle(
        engine,
        { queue.addLast(it) },
        { states.add(lifecycleSnapshot()) },
        { failures.add(it) }
    )

    private fun lifecycleSnapshot(): EngineStatus = lifecycle.snapshot().status
    private fun drain() {
        while (queue.isNotEmpty()) queue.removeFirst().invoke()
    }

    @Test fun relaunchCancelsQueuedStopAndKeepsRunningEngine() {
        lifecycle.start()
        drain()
        lifecycle.stop()
        lifecycle.start()
        drain()
        assertEquals(EngineStatus.RUNNING, lifecycle.snapshot().status)
        assertEquals(8765, lifecycle.snapshot().port)
        assertEquals(1, engine.starts)
        assertEquals(0, engine.stops)
    }

    @Test fun relaunchDuringStopRestartsAfterTheStopCompletes() {
        lifecycle.start()
        drain()
        engine.duringStop = { lifecycle.start() }
        lifecycle.stop()
        drain()
        assertEquals(EngineStatus.RUNNING, lifecycle.snapshot().status)
        assertEquals(8766, lifecycle.snapshot().port)
        assertEquals(2, engine.starts)
        assertEquals(1, engine.stops)
        assertEquals(0, states.count { it == EngineStatus.STOPPED })
    }

    @Test fun failedStopRetainsPortAndRelaunchReusesLiveEngine() {
        lifecycle.start()
        drain()
        val failure = IllegalStateException("cannot close")
        engine.failure = failure
        lifecycle.stop()
        drain()
        val failed = lifecycle.snapshot()
        assertEquals(EngineStatus.STOP_FAILED, failed.status)
        assertEquals(8765, failed.port)
        assertSame(failure, failed.failure)
        assertSame(failure, failures.single())
        lifecycle.start()
        drain()
        assertEquals(EngineStatus.RUNNING, lifecycle.snapshot().status)
        assertEquals(8765, lifecycle.snapshot().port)
        assertEquals(1, engine.starts)
        engine.failure = null
        lifecycle.stop()
        drain()
        assertEquals(EngineStatus.STOPPED, lifecycle.snapshot().status)
        assertEquals(0, lifecycle.snapshot().port)
    }

    @Test fun stopBeforeQueuedStartDoesNotStartTheEngine() {
        lifecycle.start()
        lifecycle.stop()
        drain()
        assertEquals(0, engine.starts)
        assertEquals(EngineStatus.STOPPED, lifecycle.snapshot().status)
    }

    @Test fun stalePortIsNotReusedWithoutAHealthyServer() {
        engine.currentPort = 9000
        engine.serving = false
        lifecycle.start()
        drain()
        assertEquals(1, engine.stops)
        assertEquals(1, engine.starts)
        assertEquals(8765, lifecycle.snapshot().port)
        assertEquals(EngineStatus.RUNNING, lifecycle.snapshot().status)
    }

    @Test fun timeoutKeepsExistingEngineAndPort() {
        lifecycle.start()
        drain()
        engine.unknown = true
        lifecycle.start()
        drain()
        assertEquals(EngineStatus.RUNNING, lifecycle.snapshot().status)
        assertEquals(8765, lifecycle.snapshot().port)
        assertEquals(1, engine.starts)
        assertEquals(0, engine.stops)
    }

    @Test fun stalePortIsNotReportedRunningWhenItCannotBeReleased() {
        engine.currentPort = 9000
        engine.serving = false
        engine.failure = IllegalStateException("cannot release")
        lifecycle.start()
        drain()
        assertEquals(0, engine.starts)
        assertEquals(EngineStatus.START_FAILED, lifecycle.snapshot().status)
        assertEquals(0, lifecycle.snapshot().port)
    }

    @Test fun closedServerAfterStopErrorHasNoPortAndCanRestart() {
        lifecycle.start()
        drain()
        engine.closeBeforeFailure = true
        engine.failure = IllegalStateException("closed with error")
        lifecycle.stop()
        drain()
        assertEquals(EngineStatus.STOP_FAILED, lifecycle.snapshot().status)
        assertEquals(0, lifecycle.snapshot().port)
        engine.failure = null
        lifecycle.start()
        drain()
        assertEquals(2, engine.starts)
        assertEquals(8766, lifecycle.snapshot().port)
    }

    @Test fun notificationStopDuringStartupIsNotIgnored() {
        val view = ActivityEngineState(42)
        assertEquals(ActivityEngineAction.WAIT, view.onUpdate(
            EngineSnapshot(EngineStatus.STOPPED, 0, startRequestId = 41)
        ))
        lifecycle.start(42)
        lifecycle.stop()
        drain()
        assertEquals(42L, lifecycle.snapshot().startRequestId)
        assertEquals(2L, lifecycle.snapshot().generation)
        assertEquals(ActivityEngineAction.FINISH, view.onUpdate(lifecycle.snapshot()))
    }

    @Test fun notificationStopFailureDuringStartupIsReported() {
        val view = ActivityEngineState(42)
        val failure = IllegalStateException("stop failed")
        assertEquals(ActivityEngineAction.WAIT, view.onUpdate(
            EngineSnapshot(EngineStatus.STOP_FAILED, 8765, failure, startRequestId = 41)
        ))
        lifecycle.start(42)
        lifecycle.stop()
        engine.failure = failure
        drain()
        assertEquals(42L, lifecycle.snapshot().startRequestId)
        assertEquals(ActivityEngineAction.STOP_ERROR, view.onUpdate(lifecycle.snapshot()))
    }

    @Test fun activityHonorsStopFromNewerStartRequest() {
        val view = ActivityEngineState(42)
        assertEquals(ActivityEngineAction.FINISH, view.onUpdate(
            EngineSnapshot(EngineStatus.STOPPED, 0, startRequestId = 43)
        ))
    }

    @Test fun activityIgnoresOldStoppedStateWhileWaitingForStart() {
        val view = ActivityEngineState(42)
        assertEquals(ActivityEngineAction.WAIT, view.onUpdate(EngineSnapshot(EngineStatus.STOPPED, 0)))
        assertEquals(ActivityEngineAction.READY, view.onUpdate(EngineSnapshot(EngineStatus.RUNNING, 8765, startRequestId = 42)))
        assertEquals(ActivityEngineAction.FINISH, view.onUpdate(EngineSnapshot(EngineStatus.STOPPED, 0, startRequestId = 42)))
    }

    @Test fun activityCanStopWhileWaitingAndReportsStopFailure() {
        val view = ActivityEngineState(42)
        assertEquals(ActivityEngineAction.STOP_ERROR, view.onUpdate(
            EngineSnapshot(EngineStatus.STOP_FAILED, 8765, IllegalStateException("cannot close"), startRequestId = 42)
        ))
        assertEquals(ActivityEngineAction.FINISH, view.onUpdate(EngineSnapshot(EngineStatus.STOPPED, 0, startRequestId = 42)))
    }

    @Test fun dismissingStopErrorRestartsBlankActivityWithFreshRequest() {
        val view = ActivityEngineState(42)
        assertEquals(ActivityEngineAction.STOP_ERROR, view.onUpdate(
            EngineSnapshot(EngineStatus.STOP_FAILED, 0, startRequestId = 42)
        ))
        assertTrue(view.recoverAfterStopError(hasPage = false, newStartId = 43))
        assertEquals(ActivityEngineAction.WAIT, view.onUpdate(
            EngineSnapshot(EngineStatus.STOP_FAILED, 0, startRequestId = 42)
        ))
        assertEquals(ActivityEngineAction.READY, view.onUpdate(
            EngineSnapshot(EngineStatus.RUNNING, 8765, startRequestId = 43)
        ))
    }

    @Test fun dismissingStopErrorKeepsAnInitializedPage() {
        val view = ActivityEngineState(42)
        assertFalse(view.recoverAfterStopError(hasPage = true, newStartId = 43))
        assertEquals(ActivityEngineAction.READY, view.onUpdate(
            EngineSnapshot(EngineStatus.RUNNING, 8765, startRequestId = 42)
        ))
    }
}
