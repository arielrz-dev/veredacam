package ar.veredacam

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.hardware.SensorManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.view.OrientationEventListener
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import ar.veredacam.data.CameraCredentialsStore
import ar.veredacam.network.ControlWsClient
import ar.veredacam.service.CameraSpikeService
import ar.veredacam.service.SpikeState
import ar.veredacam.service.StreamStatus
import ar.veredacam.telemetry.HardwareProbe
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            MaterialTheme(colorScheme = darkColorScheme()) {
                Surface(modifier = Modifier.fillMaxSize()) {
                    CameraHomeScreen()
                }
            }
        }
    }
}

@Composable
private fun CameraHomeScreen() {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val snap by SpikeState.snapshot.collectAsState()
    val hwInfo = remember { HardwareProbe.probeRearCamera(context) }

    var creds by remember { mutableStateOf(CameraCredentialsStore.load(context)) }
    var serverUrl by remember { mutableStateOf("http://192.168.1.42:8080") }
    var cameraName by remember { mutableStateOf("${Build.MANUFACTURER} ${Build.MODEL}") }
    var pairingCode by remember { mutableStateOf("") }
    var pairingBusy by remember { mutableStateOf(false) }
    var pairingError by remember { mutableStateOf("") }

    fun performPair(targetServer: String, targetCode: String) {
        pairingBusy = true
        pairingError = ""
        scope.launch {
            val res = withContext(Dispatchers.IO) {
                ControlWsClient.pairBlocking(targetServer, targetCode, cameraName)
            }
            pairingBusy = false
            res.onSuccess { paired ->
                CameraCredentialsStore.save(context, paired)
                creds = paired
                pairingCode = ""
            }.onFailure { err ->
                pairingError = err.message ?: "Error al emparejar"
            }
        }
    }

    val qrLauncher = rememberLauncherForActivityResult(ScanContract()) { result ->
        val raw = result.contents ?: return@rememberLauncherForActivityResult
        try {
            val obj = JSONObject(raw)
            val qrServer = obj.getString("serverUrl").trim()
            val qrCode = obj.getString("code").trim().uppercase()
            if (qrServer.isNotEmpty() && qrCode.length == 6) {
                serverUrl = qrServer
                pairingCode = qrCode
                performPair(qrServer, qrCode)
            } else {
                pairingError = "QR inválido"
            }
        } catch (_: Exception) {
            pairingError = "El QR escaneado no es de Veredacam"
        }
    }

    var currentSensorDeg by remember { mutableIntStateOf(0) }
    DisposableEffect(context) {
        val listener = object : OrientationEventListener(context, SensorManager.SENSOR_DELAY_NORMAL) {
            override fun onOrientationChanged(orientation: Int) {
                if (orientation == ORIENTATION_UNKNOWN) return
                currentSensorDeg = (((orientation + 45) / 90) % 4) * 90
            }
        }
        if (listener.canDetectOrientation()) listener.enable()
        onDispose { listener.disable() }
    }

    val pm = remember { context.getSystemService(Context.POWER_SERVICE) as PowerManager }
    var batteryIgnored by remember { mutableStateOf(pm.isIgnoringBatteryOptimizations(context.packageName)) }

    fun startCameraService() {
        val intent = Intent(context, CameraSpikeService::class.java).apply {
            action = CameraSpikeService.ACTION_START
            putExtra(CameraSpikeService.EXTRA_INITIAL_SENSOR_DEG, currentSensorDeg)
        }
        context.startForegroundService(intent)
    }

    val permLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions()
    ) { results ->
        val camOk = results[Manifest.permission.CAMERA] == true ||
            ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED
        val micOk = results[Manifest.permission.RECORD_AUDIO] == true ||
            ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
        if (camOk && micOk) {
            startCameraService()
        }
    }

    val isRunning = snap.status != StreamStatus.IDLE

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(
            text = "Veredacam · Cámara",
            style = MaterialTheme.typography.headlineSmall,
            fontWeight = FontWeight.Bold,
        )

        if (creds == null) {
            Card(
                modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
            ) {
                Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("Emparejar con tu PC", fontWeight = FontWeight.Bold)
                    Button(
                        onClick = {
                            val opts = ScanOptions().apply {
                                setDesiredBarcodeFormats(ScanOptions.QR_CODE)
                                setPrompt("Apuntá al código QR en el monitor de tu PC")
                                setBeepEnabled(false)
                                setOrientationLocked(true)
                            }
                            qrLauncher.launch(opts)
                        },
                        enabled = !pairingBusy,
                        colors = ButtonDefaults.buttonColors(containerColor = Color(0xFF1565C0)),
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(52.dp),
                    ) {
                        Text("Escanear QR desde la PC", fontWeight = FontWeight.Bold)
                    }
                    Text(
                        text = "O ingresá los datos manualmente:",
                        style = MaterialTheme.typography.bodySmall,
                        color = Color(0xFF94A3B8),
                    )
                    OutlinedTextField(
                        value = serverUrl,
                        onValueChange = { serverUrl = it },
                        label = { Text("Servidor PC") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = cameraName,
                        onValueChange = { cameraName = it },
                        label = { Text("Nombre de esta cámara") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = pairingCode,
                        onValueChange = { pairingCode = it.uppercase().take(6) },
                        label = { Text("Código de 6 caracteres") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    if (pairingError.isNotEmpty()) {
                        Text(pairingError, color = Color(0xFFEF5350))
                    }
                    OutlinedButton(
                        onClick = { performPair(serverUrl, pairingCode) },
                        enabled = !pairingBusy && pairingCode.trim().length == 6,
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(48.dp),
                    ) {
                        Text(if (pairingBusy) "Emparejando..." else "Emparejar manualmente")
                    }
                }
            }
        } else {
            val activeCreds = creds!!
            Card(
                modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
            ) {
                Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text("Emparejada: ${activeCreds.cameraName}", fontWeight = FontWeight.Bold)
                    Text("ID: ${activeCreds.cameraId} · Servidor: ${activeCreds.serverUrl}", fontFamily = FontFamily.Monospace)
                    Text("Todos los controles (zoom, girar, brillo, linterna, calidad) se manejan desde tu PC.")
                }
            }

            Button(
                onClick = {
                    if (isRunning) {
                        context.startService(
                            Intent(context, CameraSpikeService::class.java).apply {
                                action = CameraSpikeService.ACTION_STOP
                            }
                        )
                    } else {
                        val needed = mutableListOf(
                            Manifest.permission.CAMERA,
                            Manifest.permission.RECORD_AUDIO,
                        )
                        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                            needed.add(Manifest.permission.POST_NOTIFICATIONS)
                        }
                        val missing = needed.filter {
                            ContextCompat.checkSelfPermission(context, it) != PackageManager.PERMISSION_GRANTED
                        }
                        if (missing.isEmpty()) {
                            startCameraService()
                        } else {
                            permLauncher.launch(missing.toTypedArray())
                        }
                    }
                },
                colors = ButtonDefaults.buttonColors(
                    containerColor = if (isRunning) Color(0xFFB71C1C) else Color(0xFF1B5E20),
                ),
                modifier = Modifier
                    .fillMaxWidth()
                    .height(54.dp),
            ) {
                Text(
                    text = if (isRunning) "Detener cámara" else "Iniciar cámara (luego apagar pantalla)",
                    fontWeight = FontWeight.Bold,
                )
            }

            OutlinedButton(
                onClick = {
                    val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
                        data = Uri.parse("package:${context.packageName}")
                    }
                    context.startActivity(intent)
                    batteryIgnored = pm.isIgnoringBatteryOptimizations(context.packageName)
                },
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(if (batteryIgnored) "Ahorro de batería: excluido" else "Excluir del ahorro de batería")
            }

            Card(
                modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
            ) {
                Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text("Estado en vivo", fontWeight = FontWeight.Bold)
                    Text(
                        "Stream: ${snap.status.name} · Control PC: ${if (snap.wsConnected) "CONECTADO" else "DESCONECTADO"}",
                        fontFamily = FontFamily.Monospace,
                    )
                    Text(
                        "${snap.resolution} · ${snap.orientationLabel} · Audio: ${snap.audioCodec} · Zoom: ${"%.1f".format(snap.zoom)}x",
                        fontFamily = FontFamily.Monospace,
                    )
                    Text(
                        "Bitrate: ${snap.liveBitrateKbps} kbps · Uptime: ${snap.uptimeSeconds}s · Reconexiones: ${snap.reconnectCount}",
                        fontFamily = FontFamily.Monospace,
                    )
                    Text(
                        "Batería: ${snap.battery.percent}% · ${snap.battery.tempC} °C · Cargando: ${snap.battery.isCharging}",
                        fontFamily = FontFamily.Monospace,
                        color = if (snap.thermalWarning) Color(0xFFFF8A65) else Color.Unspecified,
                    )
                    Text("Detalle: ${snap.lastMessage}")
                }
            }

            OutlinedButton(
                onClick = {
                    if (isRunning) {
                        context.startService(
                            Intent(context, CameraSpikeService::class.java).apply {
                                action = CameraSpikeService.ACTION_STOP
                            }
                        )
                    }
                    CameraCredentialsStore.clear(context)
                    creds = null
                },
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text("Desemparejar esta cámara")
            }
        }

        Card(
            modifier = Modifier.fillMaxWidth(),
            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
        ) {
            Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text("Hardware", fontWeight = FontWeight.Bold)
                Text("${hwInfo.deviceModel} · Android ${hwInfo.androidVersion} (API ${hwInfo.apiLevel})", fontFamily = FontFamily.Monospace)
                Text("Camera2: ${hwInfo.hardwareLevel} · Foco manual: ${hwInfo.supportsManualFocus}", fontFamily = FontFamily.Monospace)
            }
        }

        Spacer(modifier = Modifier.height(16.dp))
    }
}
