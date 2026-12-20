package ar.veredacam.network

import android.os.Handler
import android.os.Looper
import android.util.Log
import ar.veredacam.data.PairedCredentials
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import java.util.concurrent.TimeUnit

data class RemoteCameraSettings(
    val resolution: String = "720p",
    val fps: Int = 10,
    val bitrateKbps: Int = 1800,
    val orientationMode: String = "auto",
    val audioEnabled: Boolean = true,
    val autoFocus: Boolean = true,
    val zoom: Float = 1.0f,
    val exposure: Int = 0,
    val lantern: Boolean = false,
    val paused: Boolean = false,
)

interface ControlWsCallbacks {
    fun onWsConnected()
    fun onWsDisconnected()
    fun onRemoteSettings(settings: RemoteCameraSettings)
    fun onRemoteControl(action: String, value: Any?)
}

class ControlWsClient(
    private val creds: PairedCredentials,
    private val callbacks: ControlWsCallbacks,
) {
    private val handler = Handler(Looper.getMainLooper())
    private val http = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .pingInterval(20, TimeUnit.SECONDS)
        .build()

    private var ws: WebSocket? = null
    private var running = false
    private var retryDelayMs = 1_000L

    private val reconnectRunnable = Runnable {
        if (running) connectInternal()
    }

    fun start() {
        running = true
        retryDelayMs = 1_000L
        connectInternal()
    }

    fun stop() {
        running = false
        handler.removeCallbacks(reconnectRunnable)
        ws?.close(1000, "service_stopped")
        ws = null
    }

    fun sendJson(obj: JSONObject) {
        ws?.send(obj.toString())
    }

    private fun connectInternal() {
        handler.removeCallbacks(reconnectRunnable)
        val req = Request.Builder()
            .url(creds.wsUrl)
            .header("Authorization", "Bearer ${creds.token}")
            .build()

        ws = http.newWebSocket(req, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                retryDelayMs = 1_000L
                Log.i(TAG, "Control WS connected to ${creds.wsUrl}")
                handler.post { callbacks.onWsConnected() }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                try {
                    val msg = JSONObject(text)
                    when (msg.optString("type")) {
                        "camera_settings" -> {
                            val s = msg.optJSONObject("settings") ?: return
                            val parsed = RemoteCameraSettings(
                                resolution = s.optString("resolution", "720p"),
                                fps = s.optInt("fps", 15),
                                bitrateKbps = s.optInt("bitrateKbps", 3000),
                                orientationMode = s.optString("orientationMode", "auto"),
                                audioEnabled = s.optBoolean("audioEnabled", true),
                                autoFocus = s.optBoolean("autoFocus", true),
                                zoom = s.optDouble("zoom", 1.0).toFloat(),
                                exposure = s.optInt("exposure", 0),
                                lantern = s.optBoolean("lantern", false),
                                paused = s.optBoolean("paused", false),
                            )
                            handler.post { callbacks.onRemoteSettings(parsed) }
                        }
                        "camera_control" -> {
                            val c = msg.optJSONObject("control") ?: return
                            val action = c.optString("action", "")
                            val value = if (c.has("value") && !c.isNull("value")) c.get("value") else null
                            if (action.isNotEmpty()) {
                                handler.post { callbacks.onRemoteControl(action, value) }
                            }
                        }
                    }
                } catch (e: Exception) {
                    Log.w(TAG, "WS message parse error: ${e.message}")
                }
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                Log.w(TAG, "Control WS closed: $code $reason")
                handler.post { callbacks.onWsDisconnected() }
                scheduleReconnect()
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                Log.w(TAG, "Control WS failure: ${t.message}")
                handler.post { callbacks.onWsDisconnected() }
                scheduleReconnect()
            }
        })
    }

    private fun scheduleReconnect() {
        if (!running) return
        val delay = retryDelayMs
        retryDelayMs = (retryDelayMs * 2).coerceAtMost(30_000L)
        handler.removeCallbacks(reconnectRunnable)
        handler.postDelayed(reconnectRunnable, delay)
    }

    companion object {
        private const val TAG = "VeredacamWS"
        private val JSON_MEDIA = "application/json; charset=utf-8".toMediaType()

        fun pairBlocking(serverUrl: String, code: String, cameraName: String): Result<PairedCredentials> {
            return try {
                val base = serverUrl.trim().trimEnd('/')
                val client = OkHttpClient.Builder()
                    .connectTimeout(10, TimeUnit.SECONDS)
                    .readTimeout(10, TimeUnit.SECONDS)
                    .build()
                val bodyJson = JSONObject()
                    .put("code", code.trim().uppercase())
                    .put("name", cameraName.trim())
                    .toString()
                val req = Request.Builder()
                    .url("$base/api/cameras/pair")
                    .post(bodyJson.toRequestBody(JSON_MEDIA))
                    .build()
                client.newCall(req).execute().use { resp ->
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) {
                        val errMsg = try {
                            JSONObject(text).optString("error", "HTTP ${resp.code}")
                        } catch (_: Exception) {
                            "HTTP ${resp.code}"
                        }
                        return Result.failure(IllegalStateException(errMsg))
                    }
                    val obj = JSONObject(text)
                    val creds = PairedCredentials(
                        serverUrl = base,
                        cameraId = obj.getString("cameraId"),
                        cameraName = obj.optString("name", cameraName),
                        token = obj.getString("token"),
                        rtspUrl = obj.getString("rtspUrl"),
                        wsUrl = obj.getString("wsUrl"),
                    )
                    Result.success(creds)
                }
            } catch (e: Exception) {
                Result.failure(e)
            }
        }
    }
}
