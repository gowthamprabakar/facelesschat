package com.terminalphone.chat

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.content.Context
import android.content.Intent
import android.app.PendingIntent
import android.os.Build
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationCompat
import kotlin.concurrent.thread
import mobile.Mobile
import org.json.JSONArray

// TorService keeps the Go core (Tor, onion listener, retry worker) alive in the
// background as a foreground service, and polls the message store to raise a
// notification for each newly received message. The UI talks to the same
// process-global Mobile singleton directly.
class TorService : Service() {
    private val seenIncoming = java.util.Collections.synchronizedSet(HashSet<String>())
    private var notifSeq = 100
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        startForeground(NOTIF_ID, buildNotification("Starting Tor…"))
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        thread(name = "tor-core") {
            try {
                Mobile.setTorPath(applicationInfo.nativeLibraryDir + "/libtor.so")
                Mobile.init(filesDir.absolutePath)
                Mobile.startTor()
                val onion = Mobile.myOnion()
                updateNotification(if (onion.isNotEmpty()) onion else "Tor ready")
                startMessageNotifier()
            } catch (t: Throwable) {
                Log.e(TAG, "core start failed", t)
                updateNotification("Error: ${t.message}")
            }
        }
        return START_STICKY
    }

    // startMessageNotifier polls the store and posts a notification for each new
    // incoming message. Existing messages are primed as "seen" so only messages
    // that arrive after startup raise a notification.
    private fun startMessageNotifier() {
        thread(name = "notif-poll") {
            scanIncoming { _, _ -> } // prime: mark current incoming as seen
            while (true) {
                try {
                    Thread.sleep(2000)
                } catch (_: InterruptedException) {
                    break
                }
                runCatching { scanIncoming { peer, body -> postMessageNotification(peer, body) } }
            }
        }
    }

    private fun scanIncoming(onNew: (peer: String, body: String) -> Unit) {
        val contacts = runCatching { JSONArray(Mobile.contacts()) }.getOrNull() ?: return
        for (i in 0 until contacts.length()) {
            val peer = contacts.optJSONObject(i)?.optString("onion").orEmpty()
            if (peer.isEmpty()) continue
            val msgs = runCatching { JSONArray(Mobile.messages(peer)) }.getOrNull() ?: continue
            for (j in 0 until msgs.length()) {
                val m = msgs.optJSONObject(j) ?: continue
                if (m.optString("dir") != "in") continue
                val id = m.optString("id")
                if (id.isEmpty() || !seenIncoming.add(id)) continue // add() false => already seen
                onNew(peer, m.optString("body"))
            }
        }
    }

    private fun postMessageNotification(peer: String, body: String) {
        val mgr = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            mgr.createNotificationChannel(
                NotificationChannel(MSG_CHANNEL, "Messages", NotificationManager.IMPORTANCE_HIGH)
            )
        }
        val tap = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val n = NotificationCompat.Builder(this, MSG_CHANNEL)
            .setContentTitle("New message · ${peer.take(12)}…")
            .setContentText(body)
            .setSmallIcon(android.R.drawable.ic_dialog_email)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setAutoCancel(true)
            .setContentIntent(tap)
            .build()
        mgr.notify(notifSeq++, n)
    }

    override fun onDestroy() {
        try {
            Mobile.stop()
        } catch (_: Throwable) {
        }
        super.onDestroy()
    }

    private fun buildNotification(text: String): Notification {
        val mgr = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            mgr.createNotificationChannel(
                NotificationChannel(CHANNEL, "TerminalPhone", NotificationManager.IMPORTANCE_LOW)
            )
        }
        return NotificationCompat.Builder(this, CHANNEL)
            .setContentTitle("TerminalPhone")
            .setContentText(text)
            .setSmallIcon(android.R.drawable.ic_dialog_email)
            .setOngoing(true)
            .build()
    }

    private fun updateNotification(text: String) {
        (getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager)
            .notify(NOTIF_ID, buildNotification(text))
    }

    companion object {
        private const val TAG = "TpService"
        private const val CHANNEL = "tor"
        private const val MSG_CHANNEL = "messages"
        private const val NOTIF_ID = 1

        fun start(ctx: Context) {
            val i = Intent(ctx, TorService::class.java)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                ctx.startForegroundService(i)
            } else {
                ctx.startService(i)
            }
        }
    }
}
