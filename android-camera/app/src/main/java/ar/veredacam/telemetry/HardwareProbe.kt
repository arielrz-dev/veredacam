package ar.veredacam.telemetry

import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CameraMetadata
import android.os.BatteryManager
import android.os.Build

data class BatteryTelemetry(
    val percent: Int,
    val tempC: Float,
    val isCharging: Boolean,
)

data class CameraHardwareInfo(
    val deviceModel: String,
    val androidVersion: String,
    val apiLevel: Int,
    val hardwareLevel: String,
    val fpsRanges: String,
    val supportsManualFocus: Boolean,
    val focalLengthMm: Float?,
    val sensorHeightMm: Float?,
)

object HardwareProbe {

    fun readBattery(context: Context): BatteryTelemetry {
        val intent = context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        if (intent == null) {
            return BatteryTelemetry(percent = -1, tempC = 0f, isCharging = false)
        }
        val level = intent.getIntExtra(BatteryManager.EXTRA_LEVEL, -1)
        val scale = intent.getIntExtra(BatteryManager.EXTRA_SCALE, 100).coerceAtLeast(1)
        val pct = if (level >= 0) (level * 100) / scale else -1
        val tempTenths = intent.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, 0)
        val status = intent.getIntExtra(BatteryManager.EXTRA_STATUS, -1)
        val charging = status == BatteryManager.BATTERY_STATUS_CHARGING ||
            status == BatteryManager.BATTERY_STATUS_FULL
        return BatteryTelemetry(
            percent = pct,
            tempC = tempTenths / 10f,
            isCharging = charging,
        )
    }

    fun probeRearCamera(context: Context): CameraHardwareInfo {
        val manager = context.getSystemService(Context.CAMERA_SERVICE) as CameraManager
        var levelStr = "UNKNOWN"
        var fpsStr = "-"
        var manualFocus = false
        var focal: Float? = null
        var sensorHeight: Float? = null

        try {
            val backId = manager.cameraIdList.firstOrNull { id ->
                val chars = manager.getCameraCharacteristics(id)
                chars.get(CameraCharacteristics.LENS_FACING) == CameraCharacteristics.LENS_FACING_BACK
            }
            if (backId != null) {
                val chars = manager.getCameraCharacteristics(backId)
                levelStr = when (chars.get(CameraCharacteristics.INFO_SUPPORTED_HARDWARE_LEVEL)) {
                    CameraMetadata.INFO_SUPPORTED_HARDWARE_LEVEL_LEGACY -> "LEGACY"
                    CameraMetadata.INFO_SUPPORTED_HARDWARE_LEVEL_LIMITED -> "LIMITED"
                    CameraMetadata.INFO_SUPPORTED_HARDWARE_LEVEL_FULL -> "FULL"
                    CameraMetadata.INFO_SUPPORTED_HARDWARE_LEVEL_3 -> "LEVEL_3"
                    CameraMetadata.INFO_SUPPORTED_HARDWARE_LEVEL_EXTERNAL -> "EXTERNAL"
                    else -> "UNKNOWN"
                }
                val ranges = chars.get(CameraCharacteristics.CONTROL_AE_AVAILABLE_TARGET_FPS_RANGES)
                if (ranges != null && ranges.isNotEmpty()) {
                    fpsStr = ranges.joinToString(", ") { "[${it.lower}-${it.upper}]" }
                }
                val minFocusDist = chars.get(CameraCharacteristics.LENS_INFO_MINIMUM_FOCUS_DISTANCE) ?: 0f
                val afModes = chars.get(CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES) ?: intArrayOf()
                manualFocus = minFocusDist > 0f && afModes.contains(CameraMetadata.CONTROL_AF_MODE_OFF)
                focal = chars.get(CameraCharacteristics.LENS_INFO_AVAILABLE_FOCAL_LENGTHS)?.firstOrNull()
                sensorHeight = chars.get(CameraCharacteristics.SENSOR_INFO_PHYSICAL_SIZE)?.height
            }
        } catch (_: Exception) {
            levelStr = "ERROR_READING"
        }

        return CameraHardwareInfo(
            deviceModel = "${Build.MANUFACTURER} ${Build.MODEL}",
            androidVersion = Build.VERSION.RELEASE,
            apiLevel = Build.VERSION.SDK_INT,
            hardwareLevel = levelStr,
            fpsRanges = fpsStr,
            supportsManualFocus = manualFocus,
            focalLengthMm = focal,
            sensorHeightMm = sensorHeight,
        )
    }
}
