package io.i2p.portal.gmbc

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogWindow
import kotlinx.coroutines.*

// ─────────────────────────────────────────────────────────────────────────────
// App root
// ─────────────────────────────────────────────────────────────────────────────

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MipzdaApp(client: DesktopClient) {
    var fontSize     by remember { mutableStateOf(client.getFontSize().toFloat()) }
    var urlText      by remember { mutableStateOf("") }
    var currentUrl   by remember { mutableStateOf("") }
    var document     by remember { mutableStateOf<DocumentData?>(null) }
    var status       by remember { mutableStateOf("Ready") }
    var isLoading    by remember { mutableStateOf(false) }
    var showSettings by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    fun navigate(rawUrl: String) {
        val resolved = if (!rawUrl.startsWith("gemini://") && currentUrl.isNotEmpty()) {
            try { java.net.URI(currentUrl).resolve(rawUrl).toString() }
            catch (_: Exception) { rawUrl }
        } else rawUrl
        if (resolved.isBlank()) return

        urlText    = resolved
        currentUrl = resolved
        isLoading  = true
        status     = "Loading $resolved…"
        document   = null

        scope.launch(Dispatchers.IO) {
            try {
                val doc = client.fetchDocument(resolved) { msg ->
                    scope.launch(Dispatchers.Main) { status = msg }
                }
                withContext(Dispatchers.Main) {
                    document  = doc
                    status    = "Loaded: ${doc.title}"
                    isLoading = false
                }
            } catch (e: Exception) {
                withContext(Dispatchers.Main) {
                    status    = "Error: ${e.message ?: "unknown error"}"
                    isLoading = false
                }
            }
        }
    }

    if (showSettings) {
        SettingsDialog(
            client = client,
            onDismiss = { showSettings = false },
            onFontSizeChange = { fontSize = it },
        )
    }

    MipzdaTheme(fontSizeSp = fontSize) {
        Scaffold(
            topBar = {
                Surface(shadowElevation = 4.dp) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 8.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        OutlinedTextField(
                            value = urlText,
                            onValueChange = { urlText = it },
                            modifier = Modifier
                                .weight(1f)
                                .onKeyEvent { event ->
                                    if (event.key == Key.Enter) {
                                        navigate(urlText)
                                        true
                                    } else false
                                },
                            label = { Text("gemini:// address") },
                            singleLine = true,
                        )
                        Spacer(Modifier.width(4.dp))
                        Button(
                            onClick = { navigate(urlText) },
                            enabled = !isLoading,
                        ) { Text("Go") }
                        Spacer(Modifier.width(4.dp))
                        IconButton(onClick = { showSettings = true }) {
                            Icon(Icons.Default.Settings, contentDescription = "Settings")
                        }
                    }
                }
            },
            bottomBar = {
                Surface(shadowElevation = 4.dp) {
                    Text(
                        text = status,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 6.dp),
                        style = MaterialTheme.typography.bodySmall.copy(fontStyle = FontStyle.Italic),
                        maxLines = 2,
                    )
                }
            },
        ) { innerPadding ->
            Box(
                modifier = Modifier
                    .padding(innerPadding)
                    .fillMaxSize(),
            ) {
                when {
                    isLoading   -> CircularProgressIndicator(modifier = Modifier.align(Alignment.Center))
                    document != null -> DocumentView(doc = document!!, onNavigate = ::navigate)
                    else -> Text(
                        text = "Enter a gemini:// address above and press Go.",
                        modifier = Modifier
                            .align(Alignment.Center)
                            .padding(32.dp),
                        style = MaterialTheme.typography.bodyLarge,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }
}

// ─────────────────────────────────────────────────────────────────────────────
// Document view
// ─────────────────────────────────────────────────────────────────────────────

@Composable
fun DocumentView(doc: DocumentData, onNavigate: (String) -> Unit) {
    val scrollState = rememberScrollState()
    SelectionContainer {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(scrollState)
                .padding(horizontal = 16.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Spacer(Modifier.height(8.dp))
            for (line in doc.lines) {
                GemLine(line = line, onNavigate = onNavigate)
            }
            Spacer(Modifier.height(16.dp))
        }
    }
}

@Composable
fun GemLine(line: LineData, onNavigate: (String) -> Unit) {
    when (line.type) {
        "h1" -> Text(
            text = line.text,
            style = MaterialTheme.typography.headlineLarge.copy(fontWeight = FontWeight.Bold),
            modifier = Modifier.padding(top = 12.dp, bottom = 4.dp),
        )
        "h2" -> Text(
            text = line.text,
            style = MaterialTheme.typography.headlineMedium.copy(fontWeight = FontWeight.SemiBold),
            modifier = Modifier.padding(top = 8.dp, bottom = 2.dp),
        )
        "h3" -> Text(
            text = line.text,
            style = MaterialTheme.typography.headlineSmall,
            modifier = Modifier.padding(top = 4.dp, bottom = 2.dp),
        )
        "link" -> TextButton(
            onClick = { onNavigate(line.url) },
            contentPadding = PaddingValues(horizontal = 0.dp, vertical = 2.dp),
        ) {
            Text(
                text = "\u21D2 ${line.text}",
                color = MaterialTheme.colorScheme.primary,
            )
        }
        "list" -> Row(modifier = Modifier.padding(start = 8.dp, top = 2.dp, bottom = 2.dp)) {
            Text(text = "\u2022  ", style = MaterialTheme.typography.bodyLarge)
            Text(text = line.text, style = MaterialTheme.typography.bodyLarge)
        }
        "quote" -> QuoteLine(text = line.text)
        "pre"   -> PreLine(text = line.text)
        else    -> if (line.text.isNotBlank()) {
            Text(
                text = line.text,
                style = MaterialTheme.typography.bodyLarge,
            )
        }
    }
}

@Composable
fun QuoteLine(text: String) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .height(IntrinsicSize.Min)
            .padding(vertical = 4.dp),
    ) {
        Box(
            modifier = Modifier
                .width(4.dp)
                .fillMaxHeight()
                .background(MaterialTheme.colorScheme.primary.copy(alpha = 0.4f)),
        )
        Spacer(Modifier.width(12.dp))
        Text(
            text = text,
            style = MaterialTheme.typography.bodyLarge.copy(fontStyle = FontStyle.Italic),
        )
    }
}

@Composable
fun PreLine(text: String) {
    val scrollState = rememberScrollState()
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .background(MaterialTheme.colorScheme.surfaceVariant)
            .horizontalScroll(scrollState),
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
            softWrap = false,
        )
    }
}

// ─────────────────────────────────────────────────────────────────────────────
// Settings dialog (Desktop version uses DialogWindow instead of AlertDialog)
// ─────────────────────────────────────────────────────────────────────────────

@Composable
fun SettingsDialog(
    client: DesktopClient,
    onDismiss: () -> Unit,
    onFontSizeChange: (Float) -> Unit,
) {
    var samAddr      by remember { mutableStateOf(client.getSAMAddr()) }
    var fontSizeText by remember { mutableStateOf("%.1f".format(client.getFontSize())) }

    DialogWindow(
        onCloseRequest = onDismiss,
        title = "Settings",
    ) {
        MipzdaTheme {
            Surface(modifier = Modifier.fillMaxSize()) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text("Settings", style = MaterialTheme.typography.titleLarge)
                    Spacer(Modifier.height(4.dp))
                    OutlinedTextField(
                        value = samAddr,
                        onValueChange = { samAddr = it },
                        label = { Text("SAM Bridge Address") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = fontSizeText,
                        onValueChange = { fontSizeText = it },
                        label = { Text("Font Size (sp)") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Spacer(Modifier.height(8.dp))
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.End,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        TextButton(onClick = onDismiss) { Text("Cancel") }
                        Spacer(Modifier.width(8.dp))
                        Button(onClick = {
                            client.setSAMAddr(samAddr)
                            fontSizeText.toFloatOrNull()?.let { size ->
                                client.setFontSize(size.toDouble())
                                onFontSizeChange(size)
                            }
                            onDismiss()
                        }) { Text("Save") }
                    }
                }
            }
        }
    }
}

// ─────────────────────────────────────────────────────────────────────────────
// Theme
// ─────────────────────────────────────────────────────────────────────────────

@Composable
fun MipzdaTheme(fontSizeSp: Float = 16f, content: @Composable () -> Unit) {
    val scale = fontSizeSp / 16f
    val base  = Typography()
    fun TextStyle.scaled() = copy(fontSize = (fontSize.value * scale).sp)
    val typography = Typography(
        headlineLarge  = base.headlineLarge.scaled(),
        headlineMedium = base.headlineMedium.scaled(),
        headlineSmall  = base.headlineSmall.scaled(),
        titleLarge     = base.titleLarge.scaled(),
        titleMedium    = base.titleMedium.scaled(),
        titleSmall     = base.titleSmall.scaled(),
        bodyLarge      = base.bodyLarge.scaled(),
        bodyMedium     = base.bodyMedium.scaled(),
        bodySmall      = base.bodySmall.scaled(),
        labelLarge     = base.labelLarge.scaled(),
        labelMedium    = base.labelMedium.scaled(),
        labelSmall     = base.labelSmall.scaled(),
    )
    MaterialTheme(
        colorScheme = lightColorScheme(),
        typography  = typography,
        content     = content,
    )
}
