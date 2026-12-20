package ar.veredacam.service

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.hardware.SensorManager
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import android.view.OrientationEventListener
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import ar.veredacam.BuildConfig
import ar.veredacam.MainActivity
import ar.veredacam.data.CameraCredentialsStore
import ar.veredacam.data.PairedCredentials
import ar.veredacam.network.ControlWsCallbacks
import ar.veredacam.network.ControlWsClient
import ar.veredacam.network.RemoteCameraSettings
import ar.veredacam.telemetry.HardwareProbe
import com.pedro.common.AudioCodec
import com.pedro.common.ConnectChecker
import com.pedro.common.VideoCodec
import com.pedro.encoder.input.sources.OrientationConfig
import com.pedro.encoder.input.sources.OrientationForced
import com.pedro.encoder.input.sources.audio.MicrophoneSource
import com.pedro.encoder.input.sources.audio.NoAudioSource
import com.pedro.encoder.input.sources.video.Camera2Source
import com.pedro.library.rtsp.RtspStream
import com.pedro.rtsp.rtsp.Protocol
import org.json.JSONObject

class CameraSpikeService : Service(), ControlWsCallbacks {

    private val handler = Handler(Looper.getMainLooper())
    private var wakeLock: PowerManager.WakeLock? = null
    private var wifiLock: WifiManager.WifiLock? = null
    private var cameraSource: Camera2Source? = null
    private var rtspStream: RtspStream? = null
    private var orientationListener: OrientationEventListener? = null
    private var wsClient: ControlWsClient? = null
    private var creds: PairedCredentials? = null
    private var streamGeneration: Long = 0L

    private var settings = RemoteCameraSettings()

    // Quantized physical sensor angle: 0 (portrait), 90 (landscape right), 180 (reverse portrait), 270 (landscape left)
    private var activeSensorDegrees: Int = 0
    private var pendingSensorDegrees: Int = -1

    private var startedAtElapsedMs: Long = 0L
    private var shouldRun: Boolean = false
    private var manuallyPaused: Boolean = false
    private var thermalThrottled: Boolean = false
    private var thermalPaused: Boolean = false
    private var reconnectDelayMs: Long = 1_000L

    private val applyRotationRunnable = Runnable {
        if (!shouldRun || manuallyPaused || thermalPaused || settings.orientationMode != "auto") return@Runnable
        val target = pendingSensorDegrees
        if (target < 0 || target == activeSensorDegrees) return@Runnable
        activeSensorDegrees = target
        Log.i(TAG, "Auto-orientation changed to sensor=${activeSensorDegrees} deg -> restarting encoder")
        startStreamingInternal()
    }

    private val reconnectRunnable = Runnable {
        if (shouldRun && !manuallyPaused && !thermalPaused) {
            Log.i(TAG, "Attempting RTSP reconnect")
            startStreamingInternal()
        }
    }

    private val telemetryRunnable = object : Runnable {
        override fun run() {
            if (!shouldRun) return
            val battery = HardwareProbe.readBattery(this@CameraSpikeService)
            val uptimeSec = (SystemClock.elapsedRealtime() - startedAtElapsedMs) / 1000L
            val warn = battery.tempC >= THERMAL_WARN_C

            if (manuallyPaused) {
                SpikeState.update {
                    it.copy(
                        status = StreamStatus.PAUSED,
                        battery = battery,
                        thermalWarning = warn,
                        uptimeSeconds = uptimeSec,
                        liveBitrateKbps = 0,
                    )
                }
            } else if (battery.tempC >= THERMAL_PAUSE_C && !thermalPaused) {
                thermalPaused = true
                thermalThrottled = true
                Log.w(TAG, "THERMAL_PAUSE triggered at ${battery.tempC} C")
                stopStreamingInternal()
                SpikeState.update {
                    it.copy(
                        status = StreamStatus.THERMAL_PAUSED,
                        battery = battery,
                        thermalWarning = true,
                        uptimeSeconds = uptimeSec,
                        lastMessage = "Pausado por temperatura (${battery.tempC} °C)",
                    )
                }
            } else if (thermalPaused && battery.tempC <= THERMAL_RESUME_C) {
                thermalPaused = false
                thermalThrottled = battery.tempC >= THERMAL_RECOVER_C
                Log.i(TAG, "THERMAL_RESUME at ${battery.tempC} C (throttled=$thermalThrottled)")
                startStreamingInternal()
            } else if (!thermalPaused && !thermalThrottled && battery.tempC >= THERMAL_THROTTLE_C) {
                thermalThrottled = true
                Log.w(TAG, "THERMAL_THROTTLED triggered at ${battery.tempC} C -> dropping to ${THROTTLED_FPS} fps & 50% bitrate")
                SpikeState.update {
                    it.copy(
                        battery = battery,
                        thermalWarning = true,
                        uptimeSeconds = uptimeSec,
                        lastMessage = "Modo térmico (${battery.tempC} °C): ${THROTTLED_FPS} fps",
                    )
                }
                startStreamingInternal()
            } else if (!thermalPaused && thermalThrottled && battery.tempC <= THERMAL_RECOVER_C) {
                thermalThrottled = false
                Log.i(TAG, "THERMAL_RECOVER at ${battery.tempC} C -> restoring normal FPS/bitrate")
                startStreamingInternal()
            } else {
                SpikeState.update {
                    it.copy(
                        battery = battery,
                        thermalWarning = warn,
                        uptimeSeconds = uptimeSec,
                    )
                }
            }

            val snap = SpikeState.snapshot.value
            sendWsHeartbeat("heartbeat", snap)
            updateNotification(snap)
            handler.postDelayed(this, TELEMETRY_INTERVAL_MS)
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                stopAllAndFinish()
                return START_NOT_STICKY
            }
            ACTION_START -> {
                val loaded = CameraCredentialsStore.load(this)
                if (loaded == null) {
                    SpikeState.update {
                        it.copy(status = StreamStatus.ERROR, lastMessage = "Cámara no emparejada")
                    }
                    stopSelf()
                    return START_NOT_STICKY
                }
                creds = loaded
                activeSensorDegrees = intent.getIntExtra(EXTRA_INITIAL_SENSOR_DEG, 0)
                pendingSensorDegrees = -1

                ensureNotificationChannel()
                val notification = buildNotification("Iniciando cámara H.264...")
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    val fgType = if (settings.audioEnabled) {
                        ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA or
                            ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
                    } else {
                        ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA
                    }
                    ServiceCompat.startForeground(this, NOTIFICATION_ID, notification, fgType)
                } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    ServiceCompat.startForeground(
                        this,
                        NOTIFICATION_ID,
                        notification,
                        ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA,
                    )
                } else {
                    startForeground(NOTIFICATION_ID, notification)
                }

                acquireLocks()
                shouldRun = true
                manuallyPaused = false
                thermalThrottled = false
                thermalPaused = false
                reconnectDelayMs = 1_000L
                startedAtElapsedMs = SystemClock.elapsedRealtime()

                wsClient?.stop()
                wsClient = ControlWsClient(loaded, this).also { it.start() }

                startOrientationWatcher()

                SpikeState.update {
                    it.copy(
                        status = StreamStatus.CONNECTING,
                        url = loaded.rtspUrl,
                        orientationLabel = formatOrientationLabel(resolveEffectiveSensorDeg()),
                        reconnectCount = 0,
                        uptimeSeconds = 0,
                        battery = HardwareProbe.readBattery(this),
                        lastMessage = "Conectando a ${loaded.rtspUrl}",
                    )
                }

                handler.removeCallbacks(telemetryRunnable)
                handler.post(telemetryRunnable)
                startStreamingInternal()
            }
        }
        return START_NOT_STICKY
    }

    private fun resolveDimensions(res: String): Pair<Int, Int> = when (res) {
        "1080p" -> 1920 to 1080
        "480p" -> 640 to 480
        else -> 1280 to 720
    }

    private fun resolveEffectiveSensorDeg(): Int = when (settings.orientationMode) {
        "0" -> 0
        "90" -> 90
        "180" -> 180
        "270" -> 270
        else -> activeSensorDegrees
    }

    private fun startOrientationWatcher() {
        stopOrientationWatcher()
        if (settings.orientationMode != "auto") return

        val listener = object : OrientationEventListener(this, SensorManager.SENSOR_DELAY_NORMAL) {
            override fun onOrientationChanged(orientation: Int) {
                if (orientation == ORIENTATION_UNKNOWN || !shouldRun || thermalPaused) return
                if (settings.orientationMode != "auto") return
                val snapped = (((orientation + 45) / 90) % 4) * 90
                if (snapped == activeSensorDegrees) {
                    pendingSensorDegrees = -1
                    handler.removeCallbacks(applyRotationRunnable)
                    return
                }
                if (snapped != pendingSensorDegrees) {
                    pendingSensorDegrees = snapped
                    handler.removeCallbacks(applyRotationRunnable)
                    handler.postDelayed(applyRotationRunnable, ROTATION_DEBOUNCE_MS)
                }
            }
        }
        if (listener.canDetectOrientation()) {
            listener.enable()
            orientationListener = listener
        }
    }

    private fun stopOrientationWatcher() {
        handler.removeCallbacks(applyRotationRunnable)
        orientationListener?.disable()
        orientationListener = null
    }

    private fun startStreamingInternal() {
        handler.removeCallbacks(reconnectRunnable)
        stopStreamingInternal()

        val activeCreds = creds ?: return
        try {
            val gen = ++streamGeneration
            val checker = createConnectChecker(gen)
            val source = Camera2Source(this)
            val audioSource = if (settings.audioEnabled) MicrophoneSource() else NoAudioSource()
            val stream = RtspStream(this, checker, source, audioSource)
            stream.getStreamClient().setProtocol(Protocol.TCP)
            stream.getStreamClient().setAuthorization(activeCreds.cameraId, activeCreds.token)
            stream.setVideoCodec(VideoCodec.H264)

            val (videoWidth, videoHeight) = resolveDimensions(settings.resolution)
            val effectiveFps = if (thermalThrottled) THROTTLED_FPS else settings.fps
            val effectiveBitrateKbps = if (thermalThrottled) (settings.bitrateKbps / 2).coerceAtLeast(500) else settings.bitrateKbps
            val videoBitrate = effectiveBitrateKbps * 1000
            val sensorDeg = resolveEffectiveSensorDeg()
            val encoderRotation = (sensorDeg + 90) % 360
            val isPortrait = encoderRotation == 90 || encoderRotation == 270
            val cameraOrientation = if (encoderRotation == 0) 270 else encoderRotation - 90

            val preparedVideo = stream.prepareVideo(
                width = videoWidth,
                height = videoHeight,
                bitrate = videoBitrate,
                fps = effectiveFps,
                iFrameInterval = 4,
                rotation = encoderRotation,
            )
            if (!preparedVideo) {
                throw IllegalStateException("Hardware H.264 encoder prepareVideo() returned false")
            }

            stream.getGlInterface().autoHandleOrientation = false
            stream.getGlInterface().setOrientationConfig(
                OrientationConfig(
                    cameraOrientation = cameraOrientation,
                    isPortrait = isPortrait,
                    forced = OrientationForced.NONE,
                )
            )

            var resolvedAudioCodec = "OFF"
            if (settings.audioEnabled) {
                stream.getStreamClient().setOnlyVideo(false)
                var audioPrepared = false
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    try {
                        stream.setAudioCodec(AudioCodec.OPUS)
                        audioPrepared = stream.prepareAudio(
                            sampleRate = 48_000,
                            isStereo = false,
                            bitrate = 24 * 1024,
                            echoCanceler = false,
                            noiseSuppressor = false,
                        )
                        if (audioPrepared) resolvedAudioCodec = "OPUS"
                    } catch (e: Exception) {
                        Log.w(TAG, "OPUS prepare failed, fallback to G711: ${e.message}")
                        audioPrepared = false
                    }
                }
                if (!audioPrepared) {
                    stream.setAudioCodec(AudioCodec.G711)
                    audioPrepared = stream.prepareAudio(
                        sampleRate = 8_000,
                        isStereo = false,
                        bitrate = 64 * 1024,
                        echoCanceler = false,
                        noiseSuppressor = false,
                    )
                    resolvedAudioCodec = if (audioPrepared) "G711" else "OFF"
                    if (!audioPrepared) stream.getStreamClient().setOnlyVideo(true)
                }
            } else {
                stream.getStreamClient().setOnlyVideo(true)
            }

            cameraSource = source
            rtspStream = stream

            val outW = if (isPortrait) videoHeight else videoWidth
            val outH = if (isPortrait) videoWidth else videoHeight
            val orientLabel = formatOrientationLabel(sensorDeg)

            SpikeState.update {
                it.copy(
                    status = StreamStatus.CONNECTING,
                    resolution = settings.resolution,
                    fps = effectiveFps,
                    bitrateBps = videoBitrate,
                    audioCodec = resolvedAudioCodec,
                    orientationLabel = orientLabel,
                    lastMessage = "Conectando ${outW}x${outH}@${effectiveFps}fps ($orientLabel · audio $resolvedAudioCodec)",
                )
            }
            stream.startStream(activeCreds.rtspUrl)
            Log.i(TAG, "Stream started (gen=$gen): ${outW}x${outH}@${effectiveFps}fps ${effectiveBitrateKbps}kbps throttled=$thermalThrottled audio=$resolvedAudioCodec")
        } catch (e: Exception) {
            Log.e(TAG, "Failed to start stream: ${e.message}", e)
            SpikeState.update {
                it.copy(status = StreamStatus.ERROR, lastMessage = "Error iniciando cámara: ${e.message}")
            }
            scheduleReconnect("start_exception: ${e.message}")
        }
    }

    private fun applyLiveControlsToCamera() {
        val src = cameraSource ?: return
        try {
            val zRange = src.getZoomRange()
            val clampedZoom = settings.zoom.coerceIn(zRange.lower, zRange.upper)
            src.setZoom(clampedZoom)
        } catch (e: Exception) {
            Log.w(TAG, "setZoom error: ${e.message}")
        }
        try {
            src.setExposure(settings.exposure)
        } catch (e: Exception) {
            Log.w(TAG, "setExposure error: ${e.message}")
        }
        try {
            if (settings.lantern) src.enableLantern() else src.disableLantern()
        } catch (e: Exception) {
            Log.w(TAG, "lantern error: ${e.message}")
        }
        try {
            if (settings.autoFocus) src.enableAutoFocus() else src.disableAutoFocus()
        } catch (e: Exception) {
            Log.w(TAG, "autofocus error: ${e.message}")
        }
        SpikeState.update {
            it.copy(
                zoom = settings.zoom,
                exposure = settings.exposure,
                lantern = settings.lantern,
                autoFocus = settings.autoFocus,
            )
        }
    }

    private fun stopStreamingInternal() {
        streamGeneration++
        try {
            rtspStream?.let { s ->
                if (s.isStreaming) s.stopStream()
                s.release()
            }
        } catch (e: Exception) {
            Log.w(TAG, "Error releasing stream: ${e.message}")
        } finally {
            rtspStream = null
            cameraSource = null
        }
    }

    private fun scheduleReconnect(reason: String) {
        if (!shouldRun || manuallyPaused || thermalPaused) return
        val delay = reconnectDelayMs
        reconnectDelayMs = (reconnectDelayMs * 2).coerceAtMost(MAX_RECONNECT_DELAY_MS)
        SpikeState.update {
            it.copy(
                status = StreamStatus.RECONNECTING,
                reconnectCount = it.reconnectCount + 1,
                liveBitrateKbps = 0,
                lastMessage = "Reconectando en ${delay / 1000}s ($reason)",
            )
        }
        handler.removeCallbacks(reconnectRunnable)
        handler.postDelayed(reconnectRunnable, delay)
    }

    private fun stopAllAndFinish() {
        shouldRun = false
        stopOrientationWatcher()
        wsClient?.stop()
        wsClient = null
        handler.removeCallbacksAndMessages(null)
        stopStreamingInternal()
        releaseLocks()
        SpikeState.update {
            it.copy(
                status = StreamStatus.IDLE,
                wsConnected = false,
                liveBitrateKbps = 0,
                lastMessage = "Transmisión detenida",
            )
        }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    // --- ControlWsCallbacks ---

    override fun onWsConnected() {
        SpikeState.update { it.copy(wsConnected = true) }
        sendWsHello()
    }

    override fun onWsDisconnected() {
        SpikeState.update { it.copy(wsConnected = false) }
    }

    private fun enterManualPause() {
        manuallyPaused = true
        stopOrientationWatcher()
        handler.removeCallbacks(reconnectRunnable)
        stopStreamingInternal()
        SpikeState.update {
            it.copy(
                status = StreamStatus.PAUSED,
                liveBitrateKbps = 0,
                lastMessage = "En pausa (Standby desde PC · cámara liberada)",
            )
        }
        sendWsHeartbeat("heartbeat", SpikeState.snapshot.value)
        updateNotification(SpikeState.snapshot.value)
        Log.i(TAG, "Camera entered remote standby (PAUSED)")
    }

    private fun exitManualPause() {
        if (!manuallyPaused) return
        manuallyPaused = false
        if (settings.orientationMode == "auto") {
            startOrientationWatcher()
        }
        if (shouldRun && !thermalPaused) {
            Log.i(TAG, "Camera resuming from remote standby")
            startStreamingInternal()
        }
    }

    override fun onRemoteSettings(settings: RemoteCameraSettings) {
        val prev = this.settings
        this.settings = settings
        Log.i(TAG, "Received remote settings: $settings")

        if (settings.paused) {
            enterManualPause()
            return
        }
        if (manuallyPaused && !settings.paused) {
            exitManualPause()
            return
        }

        if (settings.orientationMode == "auto") {
            startOrientationWatcher()
        } else {
            stopOrientationWatcher()
        }

        val needsStreamRestart = prev.resolution != settings.resolution ||
            prev.fps != settings.fps ||
            prev.bitrateKbps != settings.bitrateKbps ||
            prev.orientationMode != settings.orientationMode ||
            prev.audioEnabled != settings.audioEnabled

        if (shouldRun && !thermalPaused) {
            if (needsStreamRestart) {
                startStreamingInternal()
            } else {
                applyLiveControlsToCamera()
            }
        }
    }

    override fun onRemoteControl(action: String, value: Any?) {
        Log.i(TAG, "Received remote control: action=$action value=$value")
        when (action) {
            "pause" -> {
                val pauseVal = (value as? Boolean) ?: return
                settings = settings.copy(paused = pauseVal)
                if (pauseVal) enterManualPause() else exitManualPause()
                return
            }
            "zoom" -> {
                val v = (value as? Number)?.toFloat() ?: return
                settings = settings.copy(zoom = v)
                applyLiveControlsToCamera()
            }
            "exposure" -> {
                val v = (value as? Number)?.toInt() ?: return
                settings = settings.copy(exposure = v)
                applyLiveControlsToCamera()
            }
            "lantern" -> {
                val v = (value as? Boolean) ?: return
                settings = settings.copy(lantern = v)
                applyLiveControlsToCamera()
            }
            "autofocus" -> {
                val v = (value as? Boolean) ?: return
                settings = settings.copy(autoFocus = v)
                applyLiveControlsToCamera()
            }
            "soft_restart" -> {
                if (shouldRun && !manuallyPaused && !thermalPaused) {
                    startStreamingInternal()
                }
            }
        }
        sendWsHeartbeat("heartbeat", SpikeState.snapshot.value)
    }

    private fun sendWsHello() {
        val hw = HardwareProbe.probeRearCamera(this)
        val snap = SpikeState.snapshot.value
        val bat = HardwareProbe.readBattery(this)
        var zoomMin = 1.0
        var zoomMax = 4.0
        try {
            cameraSource?.getZoomRange()?.let {
                zoomMin = it.lower.toDouble()
                zoomMax = it.upper.toDouble()
            }
        } catch (_: Exception) {}

        val obj = JSONObject()
            .put("type", "hello")
            .put("appVersion", BuildConfig.VERSION_NAME)
            .put("deviceModel", hw.deviceModel)
            .put("hardwareLevel", hw.hardwareLevel)
            .put("zoomMin", zoomMin)
            .put("zoomMax", zoomMax)
            .put("exposureMin", -6)
            .put("exposureMax", 6)
            .put("focalLengthMm", hw.focalLengthMm?.toDouble() ?: 0.0)
            .put("sensorHeightMm", hw.sensorHeightMm?.toDouble() ?: 0.0)
            .put("batteryPct", bat.percent)
            .put("batteryTempC", bat.tempC.toDouble())
            .put("isCharging", bat.isCharging)
            .put("streamState", snap.status.name)
            .put("orientationLabel", snap.orientationLabel)
            .put("liveKbps", snap.liveBitrateKbps)
            .put("streamGen", streamGeneration)
        wsClient?.sendJson(obj)
    }

    private fun sendWsHeartbeat(type: String, snap: SpikeSnapshot) {
        val obj = JSONObject()
            .put("type", type)
            .put("batteryPct", snap.battery.percent)
            .put("batteryTempC", snap.battery.tempC.toDouble())
            .put("isCharging", snap.battery.isCharging)
            .put("streamState", snap.status.name)
            .put("orientationLabel", snap.orientationLabel)
            .put("liveKbps", snap.liveBitrateKbps)
            .put("streamGen", streamGeneration)
        wsClient?.sendJson(obj)
    }

    // --- Generation-guarded ConnectChecker ---

    private fun createConnectChecker(gen: Long): ConnectChecker = object : ConnectChecker {
        override fun onConnectionStarted(url: String) {
            handler.post {
                if (gen != streamGeneration) return@post
                Log.i(TAG, "RTSP connection started (gen=$gen): $url")
            }
        }

        override fun onConnectionSuccess() {
            handler.post {
                if (gen != streamGeneration) return@post
                handler.removeCallbacks(reconnectRunnable)
                reconnectDelayMs = 1_000L
                Log.i(TAG, "RTSP connection SUCCESS (gen=$gen)")

                handler.postDelayed({
                    if (gen != streamGeneration) return@postDelayed
                    applyLiveControlsToCamera()
                    sendWsHello()
                }, 600L)

                val orientLabel = formatOrientationLabel(resolveEffectiveSensorDeg())
                val liveStatus = if (thermalThrottled) StreamStatus.THERMAL_THROTTLED else StreamStatus.STREAMING
                SpikeState.update {
                    it.copy(
                        status = liveStatus,
                        orientationLabel = orientLabel,
                        lastMessage = if (thermalThrottled) {
                            "Modo térmico (${THROTTLED_FPS} fps · $orientLabel)"
                        } else {
                            "En vivo ($orientLabel · H.264 HW · pantalla puede apagarse)"
                        },
                    )
                }
                sendWsHeartbeat("stream_online", SpikeState.snapshot.value)
            }
        }

        override fun onConnectionFailed(reason: String) {
            handler.post {
                if (gen != streamGeneration) return@post
                Log.e(TAG, "RTSP connection FAILED (gen=$gen): $reason")
                scheduleReconnect(reason)
            }
        }

        override fun onNewBitrate(bitrate: Long) {
            handler.post {
                if (gen != streamGeneration) return@post
                SpikeState.update { it.copy(liveBitrateKbps = bitrate / 1000L) }
            }
        }

        override fun onDisconnect() {
            handler.post {
                if (gen != streamGeneration) return@post
                Log.w(TAG, "RTSP disconnected (gen=$gen)")
                if (shouldRun && !thermalPaused) {
                    scheduleReconnect("disconnect")
                }
            }
        }

        override fun onAuthError() {
            handler.post {
                if (gen != streamGeneration) return@post
                Log.e(TAG, "RTSP auth error (gen=$gen)")
                SpikeState.update {
                    it.copy(status = StreamStatus.ERROR, lastMessage = "Error de autenticación RTSP (re-emparejá la cámara)")
                }
                scheduleReconnect("auth_error")
            }
        }

        override fun onAuthSuccess() {
            handler.post {
                if (gen != streamGeneration) return@post
                Log.i(TAG, "RTSP auth success (gen=$gen)")
            }
        }
    }

    private fun acquireLocks() {
        if (wakeLock == null) {
            val pm = getSystemService(Context.POWER_SERVICE) as PowerManager
            wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "veredacam:CameraWakeLock").apply {
                setReferenceCounted(false)
                acquire()
            }
        }
        if (wifiLock == null) {
            val wm = applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager
            val mode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                WifiManager.WIFI_MODE_FULL_LOW_LATENCY
            } else {
                @Suppress("DEPRECATION")
                WifiManager.WIFI_MODE_FULL_HIGH_PERF
            }
            wifiLock = wm.createWifiLock(mode, "veredacam:CameraWifiLock").apply {
                setReferenceCounted(false)
                acquire()
            }
        }
    }

    private fun releaseLocks() {
        try { wakeLock?.let { if (it.isHeld) it.release() } } catch (_: Exception) {} finally { wakeLock = null }
        try { wifiLock?.let { if (it.isHeld) it.release() } } catch (_: Exception) {} finally { wifiLock = null }
    }

    override fun onDestroy() {
        shouldRun = false
        stopOrientationWatcher()
        wsClient?.stop()
        wsClient = null
        handler.removeCallbacksAndMessages(null)
        stopStreamingInternal()
        releaseLocks()
        super.onDestroy()
    }

    private fun formatOrientationLabel(sensorDeg: Int): String = when (sensorDeg) {
        0 -> "Vertical"
        180 -> "Vertical (invertido)"
        90 -> "Horizontal (der)"
        270 -> "Horizontal (izq)"
        else -> "Auto"
    }

    private fun ensureNotificationChannel() {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val channel = NotificationChannel(
            CHANNEL_ID,
            "Cámara en vivo (Veredacam)",
            NotificationManager.IMPORTANCE_LOW,
        ).apply {
            description = "Servicio en primer plano para transmisión H.264 + audio con pantalla apagada"
        }
        nm.createNotificationChannel(channel)
    }

    private fun buildNotification(text: String): Notification {
        val openIntent = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val stopIntent = PendingIntent.getService(
            this,
            1,
            Intent(this, CameraSpikeService::class.java).apply { action = ACTION_STOP },
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setContentTitle("Veredacam")
            .setContentText(text)
            .setSmallIcon(android.R.drawable.presence_video_online)
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(android.R.drawable.ic_media_pause, "Detener", stopIntent)
            .build()
    }

    private fun updateNotification(snap: SpikeSnapshot) {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val text = "${snap.status.name} · ${snap.orientationLabel} · ${snap.liveBitrateKbps} kbps · ${snap.battery.percent}% (${snap.battery.tempC} °C)"
        nm.notify(NOTIFICATION_ID, buildNotification(text))
    }

    companion object {
        const val TAG = "VeredacamCam"
        const val CHANNEL_ID = "veredacam_camera_channel"
        const val NOTIFICATION_ID = 1001

        const val ACTION_START = "ar.veredacam.action.START"
        const val ACTION_STOP = "ar.veredacam.action.STOP"
        const val EXTRA_INITIAL_SENSOR_DEG = "extra_initial_sensor_deg"

        private const val TELEMETRY_INTERVAL_MS = 10_000L
        private const val ROTATION_DEBOUNCE_MS = 900L
        private const val MAX_RECONNECT_DELAY_MS = 30_000L
        private const val THERMAL_WARN_C = 40.0f
        private const val THERMAL_THROTTLE_C = 40.0f
        private const val THERMAL_RECOVER_C = 37.5f
        private const val THERMAL_PAUSE_C = 44.0f
        private const val THERMAL_RESUME_C = 39.0f
        private const val THROTTLED_FPS = 6
    }
}
