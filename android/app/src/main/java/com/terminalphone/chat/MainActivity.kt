package com.terminalphone.chat

import android.os.Bundle
import android.util.Log
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import mobile.Mobile

private const val TAG = "TpChat"

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Log.d(TAG, "MainActivity.onCreate() called")
        val dataDir = filesDir.absolutePath
        Log.d(TAG, "dataDir = $dataDir")
        setContent {
            MaterialTheme { TorScreen(dataDir) }
        }
        Log.d(TAG, "setContent done")
    }
}

@Composable
fun TorScreen(dataDir: String) {
    var status by remember { mutableStateOf("Starting...") }
    var onion by remember { mutableStateOf("") }
    var errorText by remember { mutableStateOf("") }

    // Start Tor ONCE on IO dispatcher.
    LaunchedEffect(Unit) {
        Log.d(TAG, "LaunchedEffect entered")
        withContext(Dispatchers.IO) {
            try {
                Log.d(TAG, "About to call Mobile.init()")
                withContext(Dispatchers.Main) { status = "Initialising..." }
                Mobile.init(dataDir)
                Log.d(TAG, "Mobile.init() returned OK")

                Log.d(TAG, "About to call Mobile.startTor()")
                withContext(Dispatchers.Main) { status = "Tor bootstrapping (this may take several minutes)..." }
                Mobile.startTor()
                Log.d(TAG, "Mobile.startTor() returned OK")

                val addr = Mobile.myOnion()
                Log.d(TAG, "Mobile.myOnion() = $addr")
                withContext(Dispatchers.Main) {
                    onion = addr
                    status = "Ready"
                }
            } catch (t: Throwable) {
                Log.e(TAG, "Error during Tor startup", t)
                val msg = "${t.javaClass.simpleName}: ${t.message ?: "no message"}"
                withContext(Dispatchers.Main) {
                    errorText = msg
                    status = "Error: $msg"
                }
            }
        }
    }

    // Poll bootstrap progress from the Go side (on IO, update UI on Main).
    LaunchedEffect(Unit) {
        Log.d(TAG, "Polling LaunchedEffect entered")
        while (true) {
            delay(3000)
            if (onion.isNotEmpty()) break
            withContext(Dispatchers.IO) {
                try {
                    val s = Mobile.status()
                    val o = Mobile.myOnion()
                    withContext(Dispatchers.Main) {
                        if (s.isNotEmpty() && s != status) status = s
                        if (o.isNotEmpty() && o != onion) onion = o
                    }
                } catch (t: Throwable) {
                    Log.w(TAG, "Polling threw", t)
                }
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center
    ) {
        Text(
            text = "TerminalPhone",
            style = MaterialTheme.typography.headlineMedium
        )

        Spacer(modifier = Modifier.height(32.dp))

        Card(modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp)) {
                Text("Status", style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.primary)
                Spacer(modifier = Modifier.height(4.dp))
                Text(status, style = MaterialTheme.typography.bodyLarge)
            }
        }

        if (onion.isNotEmpty()) {
            Spacer(modifier = Modifier.height(16.dp))
            Card(
                modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(
                    containerColor = MaterialTheme.colorScheme.primaryContainer)
            ) {
                Column(modifier = Modifier.padding(16.dp)) {
                    Text("Your Onion Address",
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onPrimaryContainer)
                    Spacer(modifier = Modifier.height(4.dp))
                    SelectionContainer {
                        Text(onion, style = MaterialTheme.typography.bodyMedium,
                            fontFamily = FontFamily.Monospace)
                    }
                }
            }
        }

        if (errorText.isNotEmpty()) {
            Spacer(modifier = Modifier.height(16.dp))
            Card(modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(
                    containerColor = MaterialTheme.colorScheme.errorContainer)
            ) {
                Text(errorText, modifier = Modifier.padding(16.dp),
                    color = MaterialTheme.colorScheme.onErrorContainer)
            }
        }

        if (onion.isEmpty() && errorText.isEmpty()) {
            Spacer(modifier = Modifier.height(16.dp))
            CircularProgressIndicator()
        }
    }
}
