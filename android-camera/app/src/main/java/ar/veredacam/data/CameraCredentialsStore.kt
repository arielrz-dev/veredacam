package ar.veredacam.data

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

data class PairedCredentials(
    val serverUrl: String,
    val cameraId: String,
    val cameraName: String,
    val token: String,
    val rtspUrl: String,
    val wsUrl: String,
)

object CameraCredentialsStore {
    private const val PREFS = "veredacam_paired_creds"
    private const val KEY_ALIAS = "veredacam_token_aes_key"
    private const val ANDROID_KEYSTORE = "AndroidKeyStore"

    fun load(context: Context): PairedCredentials? {
        val p = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val camId = p.getString("camera_id", null) ?: return null
        val encToken = p.getString("token_enc", null) ?: return null
        val token = decryptToken(encToken) ?: return null
        return PairedCredentials(
            serverUrl = p.getString("server_url", "http://192.168.1.42:8080") ?: "http://192.168.1.42:8080",
            cameraId = camId,
            cameraName = p.getString("camera_name", camId) ?: camId,
            token = token,
            rtspUrl = p.getString("rtsp_url", "") ?: "",
            wsUrl = p.getString("ws_url", "") ?: "",
        )
    }

    fun save(context: Context, creds: PairedCredentials) {
        val enc = encryptToken(creds.token)
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
            .putString("server_url", creds.serverUrl)
            .putString("camera_id", creds.cameraId)
            .putString("camera_name", creds.cameraName)
            .putString("token_enc", enc)
            .putString("rtsp_url", creds.rtspUrl)
            .putString("ws_url", creds.wsUrl)
            .apply()
    }

    fun clear(context: Context) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().clear().apply()
    }

    private fun getOrCreateKey(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        val existing = ks.getKey(KEY_ALIAS, null) as? SecretKey
        if (existing != null) return existing

        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        gen.init(spec)
        return gen.generateKey()
    }

    private fun encryptToken(plain: String): String {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, getOrCreateKey())
        val iv = cipher.iv
        val ct = cipher.doFinal(plain.toByteArray(Charsets.UTF_8))
        val combined = ByteArray(1 + iv.size + ct.size)
        combined[0] = iv.size.toByte()
        System.arraycopy(iv, 0, combined, 1, iv.size)
        System.arraycopy(ct, 0, combined, 1 + iv.size, ct.size)
        return Base64.encodeToString(combined, Base64.NO_WRAP)
    }

    private fun decryptToken(encoded: String): String? {
        return try {
            val combined = Base64.decode(encoded, Base64.NO_WRAP)
            val ivLen = combined[0].toInt() and 0xFF
            val iv = combined.copyOfRange(1, 1 + ivLen)
            val ct = combined.copyOfRange(1 + ivLen, combined.size)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, getOrCreateKey(), GCMParameterSpec(128, iv))
            String(cipher.doFinal(ct), Charsets.UTF_8)
        } catch (_: Exception) {
            null
        }
    }
}
