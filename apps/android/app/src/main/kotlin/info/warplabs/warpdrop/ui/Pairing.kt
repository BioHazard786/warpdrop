@file:OptIn(ExperimentalMaterial3ExpressiveApi::class)

package info.warplabs.warpdrop.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import info.warplabs.warpdrop.AppController
import info.warplabs.warpdrop.Platform
import info.warplabs.warpdrop.R
import io.github.alexzhirkevich.qrose.rememberQrCodePainter

/** The pairing in progress, from the first request to the result, over whichever tab is open. */
@Composable
fun PairingDialog(controller: AppController, platform: Platform) {
    val session = controller.pairing.collectAsState().value ?: return
    val s by session.state.collectAsState()
    val who = session.device.ifBlank { "the other device" }
    val paired = s.ended && s.error == null
    AlertDialog(
        onDismissRequest = { if (s.ended) controller.closePairing() }, // a tap outside must not drop a live pairing
        icon = { Glyph(if (paired) R.drawable.ic_check_circle else if (s.ended) R.drawable.ic_error else R.drawable.ic_link) },
        title = {
            Text(
                when {
                    paired -> "Paired with ${s.peer}"
                    s.ended -> "Not paired"
                    s.sas.isNotBlank() -> "Compare the code"
                    session.device.isNotBlank() -> "Asking ${session.device} to pair"
                    else -> "Pair with a device anywhere"
                },
            )
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                when {
                    paired -> Text("You'll see each other on any network now, even behind a VPN, and sends between you need no code.")
                    s.ended -> Text(s.error ?: "The pairing did not finish.")
                    s.sas.isNotBlank() -> {
                        Text(s.sas.chunked(3).joinToString(" "), style = MaterialTheme.typography.displaySmallEmphasized)
                        Text("$who shows a code too. Only if they match should it accept.")
                    }
                    s.code.isNotBlank() -> Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
                        // white backing keeps the QR scannable in dark and AMOLED themes
                        Box(Modifier.background(Color.White, RoundedCornerShape(20.dp)).padding(12.dp)) {
                            Image(rememberQrCodePainter(s.link), contentDescription = "QR code for ${s.code}", modifier = Modifier.size(160.dp))
                        }
                        Text(s.code.replace("-", "-​"), style = MaterialTheme.typography.titleMediumEmphasized, textAlign = TextAlign.Center, modifier = Modifier.padding(top = 12.dp))
                        Text(
                            "On the other device: scan this, enter the code under Receive, or run warpdrop pair join with it. It works once, while this stays open.",
                            style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center, modifier = Modifier.padding(top = 8.dp),
                        )
                        TextButton(onClick = { platform.copy(s.code) }) { Text("Copy code") }
                    }
                    session.device.isNotBlank() -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        LoadingIndicator(Modifier.size(32.dp))
                        Text("Waiting for it to answer. Both screens will show a code to compare.")
                    }
                    else -> LoadingIndicator(Modifier.size(32.dp))
                }
            }
        },
        confirmButton = {
            if (s.ended) TextButton(onClick = controller::closePairing) { Text("Done") }
            else TextButton(onClick = controller::closePairing) { Text("Cancel") }
        },
    )
}
