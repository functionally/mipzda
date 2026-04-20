package io.i2p.portal.gmbc

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.*
import mipzda.Client
import mipzda.Document
import mipzda.Line
import mipzda.ProgressListener as GoProgressListener

// ─────────────────────────────────────────────────────────────────────────────
// Activity
// ─────────────────────────────────────────────────────────────────────────────

class MainActivity : ComponentActivity() {

    private lateinit var goClient: Client

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        goClient = Client(filesDir.absolutePath)
        setContent {
            MipzdaApp(client = goClient)
        }
    }

    override fun onDestroy() {
        super.onDestroy()
        goClient.close()
    }
}

// ─────────────────────────────────────────────────────────────────────────────
// App root
// ─────────────────────────────────────────────────────────────────────────────

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MipzdaApp(client: Client) {
    var fontSize     by remember { mutableStateOf(client.getFontSize().toFloat()) }
    var urlText      by remember { mutableStateOf("") }
    var currentUrl   by remember { mutableStateOf("") }
    var document     by remember { mutableStateOf<Document?>(null) }
    var status       by remember { mutableStateOf("Ready") }
    var isLoading    by remember { mutableStateOf(false) }
    var showSettings by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    // Resolve a possibly-relative link against the current page URL, then fetch.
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
            val listener = object : GoProgressListener {
                override fun onProgress(message: String) {
                    scope.launch(Dispatchers.Main) { status = message }
                }
            }
            try {
                val doc = client.fetchDocument(resolved, listener)
                withContext(Dispatchers.Main) {
                    document  = doc
                    status    = "Loaded: ${doc.title()}"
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
                        .windowInsetsPadding(WindowInsets.statusBars)
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedTextField(
                        value = urlText,
                        onValueChange = { urlText = it },
                        modifier = Modifier.weight(1f),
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
                        .windowInsetsPadding(WindowInsets.navigationBars)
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
                isLoading  -> CircularProgressIndicator(modifier = Modifier.align(Alignment.Center))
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
    } // MipzdaTheme
}

// ─────────────────────────────────────────────────────────────────────────────
// Document view
// ─────────────────────────────────────────────────────────────────────────────

@Composable
fun DocumentView(doc: Document, onNavigate: (String) -> Unit) {
    val scrollState = rememberScrollState()
    // SelectionContainer wraps everything except interactive buttons so that
    // headings, paragraphs, quotes, and preformatted text are all selectable.
    // TextButtons (links) handle their own touch events and are not selectable,
    // which is the expected behaviour.
    SelectionContainer {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(scrollState)
                .padding(horizontal = 16.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Spacer(Modifier.height(8.dp))
            for (i in 0 until doc.len()) {
                val line = doc.get(i.toLong()) ?: continue
                GemLine(line = line, onNavigate = onNavigate)
            }
            Spacer(Modifier.height(16.dp))
        }
    }
}

@Composable
fun GemLine(line: Line, onNavigate: (String) -> Unit) {
    when (line.type()) {
        "h1" -> Text(
            text = line.text(),
            style = MaterialTheme.typography.headlineLarge.copy(fontWeight = FontWeight.Bold),
            modifier = Modifier.padding(top = 12.dp, bottom = 4.dp),
        )
        "h2" -> Text(
            text = line.text(),
            style = MaterialTheme.typography.headlineMedium.copy(fontWeight = FontWeight.SemiBold),
            modifier = Modifier.padding(top = 8.dp, bottom = 2.dp),
        )
        "h3" -> Text(
            text = line.text(),
            style = MaterialTheme.typography.headlineSmall,
            modifier = Modifier.padding(top = 4.dp, bottom = 2.dp),
        )
        "link" -> TextButton(
            onClick = { onNavigate(line.url()) },
            contentPadding = PaddingValues(horizontal = 0.dp, vertical = 2.dp),
        ) {
            Text(
                text = "\u21D2 ${line.text()}",
                color = MaterialTheme.colorScheme.primary,
            )
        }
        "list" -> Row(modifier = Modifier.padding(start = 8.dp, top = 2.dp, bottom = 2.dp)) {
            Text(text = "\u2022  ", style = MaterialTheme.typography.bodyLarge)
            Text(text = line.text(), style = MaterialTheme.typography.bodyLarge)
        }
        "quote" -> QuoteLine(text = line.text())
        "pre"   -> PreLine(text = line.text())
        else    -> if (line.text().isNotBlank()) {
            Text(
                text = line.text(),
                style = MaterialTheme.typography.bodyLarge,
            )
        }
    }
}

// Blockquote: left accent bar + italic text. Uses IntrinsicSize.Min so the
// accent bar always matches the text height regardless of line count.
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

// Preformatted line: monospace, no wrapping, horizontally scrollable.
// Each logical source line is its own composable so that SelectionContainer
// can still select individual lines.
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
// Settings dialog
// ─────────────────────────────────────────────────────────────────────────────

@Composable
fun SettingsDialog(
    client: Client,
    onDismiss: () -> Unit,
    onFontSizeChange: (Float) -> Unit,
) {
    var samAddr      by remember { mutableStateOf(client.getSAMAddr()) }
    var fontSizeText by remember { mutableStateOf("%.1f".format(client.getFontSize())) }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Settings") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = samAddr,
                    onValueChange = { samAddr = it },
                    label = { Text("SAM Bridge Address") },
                    singleLine = true,
                )
                OutlinedTextField(
                    value = fontSizeText,
                    onValueChange = { fontSizeText = it },
                    label = { Text("Font Size (sp)") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                )
            }
        },
        confirmButton = {
            TextButton(onClick = {
                client.setSAMAddr(samAddr)
                fontSizeText.toFloatOrNull()?.let { size ->
                    client.setFontSize(size.toDouble())
                    onFontSizeChange(size)
                }
                onDismiss()
            }) { Text("Save") }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancel") }
        },
    )
}

// ─────────────────────────────────────────────────────────────────────────────
// Theme
// ─────────────────────────────────────────────────────────────────────────────

@Composable
fun MipzdaTheme(fontSizeSp: Float = 16f, content: @Composable () -> Unit) {
    // Scale all typography entries proportionally from the Material3 defaults,
    // which are defined relative to a 16sp body size.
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
