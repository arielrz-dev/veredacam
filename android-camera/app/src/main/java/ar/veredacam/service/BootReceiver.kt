package ar.veredacam.service

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Build
import android.util.Log
import ar.veredacam.data.CameraCredentialsStore

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED) return
        val hasCreds = CameraCredentialsStore.load(context) != null
        Log.i(CameraSpikeService.TAG, "BOOT_COMPLETED received on API ${Build.VERSION.SDK_INT} (paired=$hasCreds)")
    }
}
