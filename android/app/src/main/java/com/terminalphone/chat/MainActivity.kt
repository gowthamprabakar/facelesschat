package com.terminalphone.chat

import android.os.Bundle
import android.widget.Toast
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
import kotlinx.coroutines.*
import mobile.Mobile

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val dataDir = filesDir.absolutePath

        setContent {
            MaterialTheme {
                TorScreen(dataDir)
            }
        }
    }
}

@Composable
fun TorScreen(dataDir: String) {
    var status by remember { mutableStateOf("Not started") }
    var onion by remember { mutableStateOf("") }
    var errorText by remember { mutableStateOf("") }
    var started by remember { mutableStateOf(false) }

    fun updateStatus(s: String) {
        status = s
        try {
            val o = Mobile.myOnion()
            if (o.isNotEmpty()) onion = o
        } catch (_: Exception) {}
    }

    LaunchedEffect(dataDir) {
        if (started) return@LaunchedEffect
        started = true

        withContext(Dispatchers.IO) {
            try {
                updateStatus("Initialising...")
                Mobile.init(dataDir)
                updateStatus("Starting Tor...")
                Mobile.startTor()
                updateStatus("Ready")
            } catch (e: Exception) {
                errorText = e.message ?: "Unknown error"
                updateStatus("Error: ${e.message}")
            }
        }
    }

    // Poll for status updates while Tor is running
    LaunchedEffect(status) {
        if (status == "Starting Tor..." || status == "Initialising...") {
            while (true) {
                delay(2000)
                try {
                    val s = Mobile.status()
                    if (s != status) updateStatus(s)
                    val o = Mobile.myOnion()
                    if (o.isNotEmpty() && o != onion) onion = o
                } catch (_: Exception) {
                    break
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

        // Status card
        Card(modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp)) {
                Text(
                    text = "Status",
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.primary
                )
                Spacer(modifier = Modifier.height(4.dp))
                Text(
                    text = status,
                    style = MaterialTheme.typography.bodyLarge
                )
            }
        }

        Spacer(modifier = Modifier.height(16.dp))

        // Onion address card (only shown when ready)
        if (onion.isNotEmpty()) {
            Card(
                modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(
                    containerColor = MaterialTheme.colorScheme.primaryContainer
                )
            ) {
                Column(modifier = Modifier.padding(16.dp)) {
                    Text(
                        text = "Your Onion Address",
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onPrimaryContainer
                    )
                    Spacer(modifier = Modifier.height(4.dp))
                    SelectionContainer {
                        Text(
                            text = onion,
                            style = MaterialTheme.typography.bodyMedium,
                            fontFamily = FontFamily.Monospace
                        )
                    }
                }
            }
        }

        // Error display
        if (errorText.isNotEmpty()) {
            Spacer(modifier = Modifier.height(16.dp))
            Card(
                modifier = Modifier.fillMaxWidth(),
                colors = CardDefaults.cardColors(
                    containerColor = MaterialTheme.colorScheme.errorContainer
                )
            ) {
                Text(
                    text = errorText,
                    modifier = Modifier.padding(16.dp),
                    color = MaterialTheme.colorScheme.onErrorContainer
                )
            }
        }

        // Progress indicator while starting
        if (status == "Initialising..." || status == "Starting Tor...") {
            Spacer(modifier = Modifier.height(16.dp))
            CircularProgressIndicator()
        }
    }
}
