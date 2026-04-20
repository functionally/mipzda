package io.i2p.portal.gmbc

import androidx.compose.ui.window.Window
import androidx.compose.ui.window.application
import com.sun.jna.Callback
import com.sun.jna.Library
import com.sun.jna.Native
import com.sun.jna.Pointer
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import java.io.File

// ─────────────────────────────────────────────────────────────────────────────
// JNA interface — mirrors the C exports in golib-cgo/main.go
// ─────────────────────────────────────────────────────────────────────────────

interface MipzdaLib : Library {
    fun MipzdaNewClient(dataDir: String): Long
    fun MipzdaClientClose(handle: Long)
    fun MipzdaClientGetSAMAddr(handle: Long): Pointer?
    fun MipzdaClientSetSAMAddr(handle: Long, addr: String)
    fun MipzdaClientGetFontSize(handle: Long): Double
    fun MipzdaClientSetFontSize(handle: Long, size: Double)
    fun MipzdaClientFetchDocument(handle: Long, url: String, cb: ProgressCallback?): Pointer?
    fun MipzdaClientGetLastError(handle: Long): Pointer?
    fun MipzdaFreeString(ptr: Pointer)

    companion object {
        val INSTANCE: MipzdaLib by lazy {
            Native.load("mipzda", MipzdaLib::class.java)
        }
    }
}

// JNA callback — matches C typedef void (*ProgressCallback)(const char*)
fun interface ProgressCallback : Callback {
    fun invoke(message: String)
}

// ─────────────────────────────────────────────────────────────────────────────
// JSON data classes (serialised by FetchDocument)
// ─────────────────────────────────────────────────────────────────────────────

@Serializable
data class LineData(
    val type: String,
    val text: String,
    val url: String = "",
)

@Serializable
data class DocumentData(
    val title: String,
    val lines: List<LineData>,
)

// ─────────────────────────────────────────────────────────────────────────────
// DesktopClient — thin wrapper around the JNA handle
// ─────────────────────────────────────────────────────────────────────────────

class DesktopClient(dataDir: String) {
    private val lib = MipzdaLib.INSTANCE
    private val handle: Long = lib.MipzdaNewClient(dataDir)
    private val json = Json { ignoreUnknownKeys = true }

    fun getSAMAddr(): String = lib.MipzdaClientGetSAMAddr(handle)?.let { ptr ->
        val s = ptr.getString(0)
        lib.MipzdaFreeString(ptr)
        s
    } ?: "127.0.0.1:7656"

    fun setSAMAddr(addr: String) = lib.MipzdaClientSetSAMAddr(handle, addr)

    fun getFontSize(): Double = lib.MipzdaClientGetFontSize(handle)

    fun setFontSize(size: Double) = lib.MipzdaClientSetFontSize(handle, size)

    /** Fetches a Gemini document and returns parsed data, or throws on error. */
    fun fetchDocument(url: String, onProgress: (String) -> Unit): DocumentData {
        val cb = ProgressCallback { msg -> onProgress(msg) }
        val ptr = lib.MipzdaClientFetchDocument(handle, url, cb)
        if (ptr == null) {
            val errPtr = lib.MipzdaClientGetLastError(handle)
            val msg = errPtr?.let { p ->
                val s = p.getString(0)
                lib.MipzdaFreeString(p)
                s
            } ?: "unknown error"
            throw RuntimeException(msg)
        }
        val jsonStr = ptr.getString(0)
        lib.MipzdaFreeString(ptr)
        return json.decodeFromString(jsonStr)
    }

    fun close() = lib.MipzdaClientClose(handle)
}

// ─────────────────────────────────────────────────────────────────────────────
// Entry point
// ─────────────────────────────────────────────────────────────────────────────

fun main() {
    val dataDir = File(System.getProperty("user.home"), ".config/mipzda-gmbc").also { it.mkdirs() }.absolutePath
    val client = DesktopClient(dataDir)
    Runtime.getRuntime().addShutdownHook(Thread { client.close() })

    application {
        Window(
            onCloseRequest = ::exitApplication,
            title = "Mipzda — Gemini over I2P",
        ) {
            MipzdaApp(client = client)
        }
    }
}
