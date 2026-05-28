package com.terminalphone.chat

import android.os.Bundle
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

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val dataDir = filesDir.absolutePath
        setContent {
            MaterialTheme { TorScreen(dataDir) }
        }
    }
}

@Composable
fun TorScreen(dataDir: String) {
    var status by remember { mutableStateOf("Starting...") }
    var onion by remember { mutableStateOf("") }
    var errorText by remember { mutableStateOf("") }

    // Start Tor ONCE on IO dispatcher.
    LaunchedEffect(Unit) {
        withContext(Dispatchers.IO) {
            try {
                // Init
                withContext(Dispatchers.Main) { status = "Initialising..." }
                Mobile.init(dataDir)

                // Start Tor (blocks until bootstrap — minutes on first run)
                withContext(Dispatchers.Main) { status = "Tor bootstrapping (this may take several minutes)..." }
                Mobile.startTor()

                // Success
                val addr = Mobile.myOnion()
                withContext(Dispatchers.Main) {
                    onion = addr
                    status = "Ready"
                }
            } catch (e: Exception) {
                val msg = e.message ?: "Unknown error"
                withContext(Dispatchers.Main) {
                    errorText = msg
                    status = "Error: $msg"
                }
            }
        }
    }

    // Poll bootstrap progress from the Go side (on IO, update UI on Main).
    LaunchedEffect(Unit) {
        while (true) {
            delay(3000)
            if (onion.isNotEmpty()) break // already ready
            withContext(Dispatchers.IO) {
                try {
                    val s = Mobile.status()
                    val o = Mobile.myOnion()
                    withContext(Dispatchers.Main) {
                        if (s.isNotEmpty() && s != status) status = s
                        if (o.isNotEmpty() && o != onion) onion = o
                    }
                } catch (_: Exception) {
                    // Tor not started yet — keep polling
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
