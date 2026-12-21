package com.plaureano.cardmaster.local

internal interface EngineBackend {
    fun start(): Int
    fun port(): Int
    fun health(port: Int): HealthStatus
    fun stop()
}

internal enum class HealthStatus { HEALTHY, DEAD, UNKNOWN }

internal enum class EngineStatus { STARTING, RUNNING, STOPPING, STOPPED, START_FAILED, STOP_FAILED }

internal data class EngineSnapshot(
    val status: EngineStatus,
    val port: Int,
    val failure: Throwable? = null,
    val startRequestId: Long = 0,
    val generation: Long = 0
)

/**
 * Engine calls run in a serial executor. Generation checks discard outdated work
 * and completions when a start and stop overlap.
 */
internal class EngineLifecycle(
    private val engine: EngineBackend,
    private val execute: (() -> Unit) -> Unit,
    private val onChange: () -> Unit,
    private val onFailure: (Throwable) -> Unit
) {
    private var generation = 0L
    private var desiredRunning = false
    private var state = EngineSnapshot(EngineStatus.STOPPED, 0)

    @Synchronized fun snapshot(): EngineSnapshot = state

    fun start(requestId: Long = 0) {
        val token = synchronized(this) {
            desiredRunning = true
            generation++
            state = EngineSnapshot(
                EngineStatus.STARTING, state.port, startRequestId = requestId, generation = generation
            )
            generation
        }
        onChange()
        execute {
            if (!isCurrent(token, true)) return@execute
            try {
                val existing = engine.port()
                val port = if (existing > 0 && health(existing) != HealthStatus.DEAD) existing else {
                    if (existing > 0) {
                        try {
                            engine.stop()
                        } catch (failure: Exception) {
                            onFailure(failure)
                        }
                        check(engine.port() == 0) { "Unhealthy engine could not be released" }
                    }
                    engine.start()
                }
                check(port > 0) { "Engine did not return a port" }
                complete(token, true, EngineSnapshot(EngineStatus.RUNNING, port))
            } catch (failure: Exception) {
                onFailure(failure)
                val port = observedPort()
                val result = if (port > 0 && health(port) != HealthStatus.DEAD) EngineSnapshot(EngineStatus.RUNNING, port)
                    else EngineSnapshot(EngineStatus.START_FAILED, 0, failure)
                complete(token, true, result)
            }
        }
    }

    fun stop() {
        val token = synchronized(this) {
            desiredRunning = false
            generation++
            state = state.copy(status = EngineStatus.STOPPING, failure = null, generation = generation)
            generation
        }
        onChange()
        execute {
            if (!isCurrent(token, false)) return@execute
            try {
                engine.stop()
                complete(token, false, EngineSnapshot(EngineStatus.STOPPED, 0))
            } catch (failure: Exception) {
                onFailure(failure)
                val port = observedPort()
                complete(token, false, EngineSnapshot(EngineStatus.STOP_FAILED, port, failure))
            }
        }
    }

    @Synchronized private fun isCurrent(token: Long, running: Boolean): Boolean =
        generation == token && desiredRunning == running

    private fun complete(token: Long, running: Boolean, result: EngineSnapshot) {
        val accepted = synchronized(this) {
            if (generation != token || desiredRunning != running) false else {
                state = result.copy(startRequestId = state.startRequestId, generation = state.generation)
                true
            }
        }
        if (accepted) onChange()
    }

    private fun observedPort(): Int = try {
        engine.port()
    } catch (failure: Exception) {
        onFailure(failure)
        snapshot().port
    }

    private fun health(port: Int): HealthStatus = try {
        engine.health(port)
    } catch (failure: Exception) {
        onFailure(failure)
        HealthStatus.UNKNOWN
    }
}

internal enum class ActivityEngineAction { WAIT, READY, FINISH, START_ERROR, STOP_ERROR }

internal class ActivityEngineState(private var requestedStartId: Long) {
    fun recoverAfterStopError(hasPage: Boolean, newStartId: Long): Boolean {
        if (hasPage) return false
        require(newStartId > requestedStartId)
        requestedStartId = newStartId
        return true
    }

    fun onUpdate(snapshot: EngineSnapshot): ActivityEngineAction {
        // Stops retain the ID of the most recent start; an older ID predates this activity.
        if (snapshot.startRequestId < requestedStartId) return ActivityEngineAction.WAIT
        return when (snapshot.status) {
            EngineStatus.STARTING, EngineStatus.STOPPING -> ActivityEngineAction.WAIT
            EngineStatus.RUNNING -> ActivityEngineAction.READY
            EngineStatus.STOPPED -> ActivityEngineAction.FINISH
            EngineStatus.START_FAILED -> ActivityEngineAction.START_ERROR
            EngineStatus.STOP_FAILED -> ActivityEngineAction.STOP_ERROR
        }
    }
}
