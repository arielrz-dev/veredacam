package ar.veredacam.service

import ar.veredacam.telemetry.BatteryTelemetry
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update

enum class StreamStatus {
    IDLE,
    CONNECTING,
    STREAMING,
    RECONNECTING,
    PAUSED,
    THERMAL_THROTTLED,
    THERMAL_PAUSED,
    ERROR,
}

data class SpikeSnapshot(
    val status: StreamStatus = StreamStatus.IDLE,
    val wsConnected: Boolean = false,
    val url: String = "",
    val resolution: String = "720p",
    val fps: Int = 10,
    val bitrateBps: Int = 1_800_000,
    val orientationLabel: String = "Auto",
    val audioCodec: String = "OPUS/G711",
    val liveBitrateKbps: Long = 0,
    val uptimeSeconds: Long = 0,
    val reconnectCount: Int = 0,
    val zoom: Float = 1.0f,
    val exposure: Int = 0,
    val lantern: Boolean = false,
    val autoFocus: Boolean = true,
    val battery: BatteryTelemetry = BatteryTelemetry(-1, 0f, false),
    val thermalWarning: Boolean = false,
    val lastMessage: String = "Listo para iniciar",
)

object SpikeState {
    private val _snapshot = MutableStateFlow(SpikeSnapshot())
    val snapshot: StateFlow<SpikeSnapshot> = _snapshot.asStateFlow()

    fun update(transform: (SpikeSnapshot) -> SpikeSnapshot) {
        _snapshot.update(transform)
    }
}
