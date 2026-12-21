package com.plaureano.cardmaster.local

import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Test

class EngineLifecycleTest {
    private class FakeEngine : EngineBackend {
        var currentPort = 0
        var starts = 0
        var stops = 0
        var failure: Exception? = null
        var duringStop: (() -> Unit)? = null

        override fun port() = currentPort
        override fun start(): Int {
            starts++
            currentPort = 8764 + starts
            return currentPort
        }
        override fun stop() {
            stops++
            duringStop?.invoke()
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

    @Test fun activityIgnoresOldStoppedStateWhileWaitingForStart() {
        val view = ActivityEngineState()
        assertEquals(ActivityEngineAction.WAIT, view.onUpdate(EngineSnapshot(EngineStatus.STOPPED, 0)))
        assertEquals(ActivityEngineAction.READY, view.onUpdate(EngineSnapshot(EngineStatus.RUNNING, 8765)))
        assertEquals(ActivityEngineAction.FINISH, view.onUpdate(EngineSnapshot(EngineStatus.STOPPED, 0)))
    }

    @Test fun activityCanStopWhileWaitingAndReportsStopFailure() {
        val view = ActivityEngineState()
        view.requestStop()
        assertEquals(ActivityEngineAction.STOP_ERROR, view.onUpdate(
            EngineSnapshot(EngineStatus.STOP_FAILED, 8765, IllegalStateException("cannot close"))
        ))
        view.requestStop()
        assertEquals(ActivityEngineAction.FINISH, view.onUpdate(EngineSnapshot(EngineStatus.STOPPED, 0)))
    }
}
