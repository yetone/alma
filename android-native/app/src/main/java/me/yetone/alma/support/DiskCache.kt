// Bytes fetched from the computer, kept on the phone across launches: a chat
// full of pictures came down again, over the relay, every time it was opened
// (Discord: Spike — slow and unreliable through the relay).
// Port of Support/DiskCache.swift.

package me.yetone.alma.support

import java.io.File
import java.security.MessageDigest

/**
 * A size-capped folder of files in the app's cache dir, one per key, least
 * recently read first out. Only for bytes that never change under their key:
 * a gallery-cache URL (named by the content's hash, or written once under its
 * message id) or a workspace file at a given size and modification time. The
 * system may empty the cache dir when storage runs low; a miss just fetches
 * again.
 */
class DiskCache(val directory: File, val capacity: Long) {
    private val lock = Any()
    /** Bytes in the folder; null until first counted. */
    private var total: Long? = null

    fun data(key: String): ByteArray? = synchronized(lock) {
        val f = File(directory, key)
        val data = try { f.readBytes() } catch (_: Throwable) { return null }
        if (data.isEmpty()) return null
        // Read just now: last to be evicted.
        f.setLastModified(System.currentTimeMillis())
        data
    }

    fun has(key: String): Boolean = File(directory, key).isFile

    fun store(data: ByteArray, key: String) {
        if (data.isEmpty() || data.size > capacity) return
        synchronized(lock) {
            directory.mkdirs()
            var size = total ?: count()
            val f = File(directory, key)
            val old = if (f.isFile) f.length() else 0L
            val tmp = File(directory, "$key.part")
            try {
                tmp.writeBytes(data)
                if (!tmp.renameTo(f)) { f.delete(); if (!tmp.renameTo(f)) throw java.io.IOException("rename") }
            } catch (_: Throwable) {
                tmp.delete()
                total = size
                return
            }
            size += data.size - old
            if (size > capacity) size = trim(capacity * 9 / 10)
            total = size
        }
    }

    /** Drops [key]'s file: bytes that turned out not to be what they were kept as. */
    fun remove(key: String) = synchronized(lock) {
        val f = File(directory, key)
        val n = if (f.isFile) f.length() else 0L
        if (f.delete()) total = total?.let { it - n }
    }

    fun removeAll() = synchronized(lock) {
        directory.deleteRecursively()
        total = 0L
    }

    private fun entries(): List<File> =
        directory.listFiles()?.filter { it.isFile && !it.name.endsWith(".part") }.orEmpty()

    private fun count(): Long = entries().sumOf { it.length() }

    /** Oldest-read first until the folder holds [limit] bytes; the new total. */
    private fun trim(limit: Long): Long {
        val all = entries().map { Triple(it, it.length(), it.lastModified()) }.sortedBy { it.third }
        var size = all.sumOf { it.second }
        for ((f, len, _) in all) {
            if (size <= limit) break
            if (f.delete()) size -= len
        }
        return size
    }

    companion object {
        val shared: DiskCache by lazy { DiskCache(File(Platform.context.cacheDir, "RemoteFiles"), 500L shl 20) }

        /**
         * The file name for [parts] (a paired computer, then what names the
         * bytes there): a hash, so a path never reaches the file system and
         * two computers' `/api/gallery/cache/x.png` stay apart.
         */
        fun key(vararg parts: String): String =
            MessageDigest.getInstance("SHA-256").digest(parts.joinToString("\n").toByteArray())
                .take(20).joinToString("") { "%02x".format(it) }
    }
}
