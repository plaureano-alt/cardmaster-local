package com.plaureano.cardmaster.local

internal interface EngineBackend {
    fun start(): Int
    fun port(): Int
    fun stop()
}

internal enum class EngineStatus { STARTING, RUNNING, STOPPING, STOPPED, START_FAILED, STOP_FAILED }

internal data class EngineSnapshot(
    val status: EngineStatus,
    val port: Int,
    val failure: Throwable? = null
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

    fun start() {
        val token = synchronized(this) {
            desiredRunning = true
            generation++
            state = EngineSnapshot(EngineStatus.STARTING, state.port)
            generation
        }
        onChange()
        execute {
            if (!isCurrent(token, true)) return@execute
            try {
                val existing = engine.port()
                val port = if (existing > 0) existing else engine.start()
                check(port > 0) { "Engine did not return a port" }
                complete(token, true, EngineSnapshot(EngineStatus.RUNNING, port))
            } catch (failure: Exception) {
                onFailure(failure)
                val port = observedPort()
                val result = if (port > 0) EngineSnapshot(EngineStatus.RUNNING, port)
                    else EngineSnapshot(EngineStatus.START_FAILED, 0, failure)
                complete(token, true, result)
            }
        }
    }

    fun stop() {
        val token = synchronized(this) {
            desiredRunning = false
            generation++
            state = EngineSnapshot(EngineStatus.STOPPING, state.port)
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
                val port = observedPort().takeIf { it > 0 } ?: snapshot().port
                complete(token, false, EngineSnapshot(EngineStatus.STOP_FAILED, port, failure))
            }
        }
    }

    @Synchronized private fun isCurrent(token: Long, running: Boolean): Boolean =
        generation == token && desiredRunning == running

    private fun complete(token: Long, running: Boolean, result: EngineSnapshot) {
        val accepted = synchronized(this) {
            if (generation != token || desiredRunning != running) false else {
                state = result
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
}

internal enum class ActivityEngineAction { WAIT, READY, FINISH, START_ERROR, STOP_ERROR }

internal class ActivityEngineState {
    private var awaitingStart = true
    private var stopRequested = false

    fun requestStop() {
        stopRequested = true
    }

    fun onUpdate(snapshot: EngineSnapshot): ActivityEngineAction = when (snapshot.status) {
        EngineStatus.STARTING, EngineStatus.STOPPING -> ActivityEngineAction.WAIT
        EngineStatus.RUNNING -> {
            awaitingStart = false
            stopRequested = false
            ActivityEngineAction.READY
        }
        EngineStatus.STOPPED ->
            if (awaitingStart && !stopRequested) ActivityEngineAction.WAIT else ActivityEngineAction.FINISH
        EngineStatus.START_FAILED -> ActivityEngineAction.START_ERROR
        EngineStatus.STOP_FAILED ->
            if (awaitingStart && !stopRequested) ActivityEngineAction.WAIT else ActivityEngineAction.STOP_ERROR
    }
}
