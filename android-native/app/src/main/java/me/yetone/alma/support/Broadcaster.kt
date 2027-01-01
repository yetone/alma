package me.yetone.alma.support

import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.callbackFlow
import java.util.concurrent.ConcurrentHashMap

/** AsyncStream fan-out: each collector gets every value, unbounded, in order. */
class Broadcaster<T> {
    private val subscribers = ConcurrentHashMap<Any, (T) -> Unit>()

    fun publish(value: T) {
        subscribers.values.forEach { it(value) }
    }

    fun stream(): Flow<T> = callbackFlow {
        val key = Any()
        subscribers[key] = { v -> trySend(v) }
        awaitClose { subscribers.remove(key) }
    }.buffer(Channel.UNLIMITED)
}
