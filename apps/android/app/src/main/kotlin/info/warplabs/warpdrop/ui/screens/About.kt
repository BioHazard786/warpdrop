@file:OptIn(ExperimentalMaterial3ExpressiveApi::class)

package info.warplabs.warpdrop.ui.screens

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.mikepenz.aboutlibraries.ui.compose.android.produceLibraries
import com.mikepenz.aboutlibraries.ui.compose.m3.LibrariesContainer
import info.warplabs.warpdrop.BuildConfig
import info.warplabs.warpdrop.R
import info.warplabs.warpdrop.ui.*
import info.warplabs.warpdrop.ui.theme.RoundedFontFamily

private const val GITHUB = "https://github.com/BioHazard786"

/** The web app's /about, as Android does it: a page under Settings with the app, a link to its family, the developer and licenses. */
@Composable
fun AboutPage(onBack: () -> Unit, onLicenses: () -> Unit) {
    val uri = LocalUriHandler.current
    TabScaffold("About", navigationIcon = { BackButton(onBack) }) {
        AppHeader()

        SectionHeader("The Warp family")
        RowGroup {
            SegmentedListItem(
                onClick = { uri.openUri("https://warplabs.info") },
                shapes = ListItemDefaults.segmentedShapes(0, 2),
                colors = rowColors(),
                leadingContent = { DeviceAvatar("Warplabs") },
                supportingContent = { Text("Warpdrop and the other Warp tools") },
                trailingContent = { Glyph(R.drawable.ic_open_in_new, null) },
            ) { Text("warplabs.info") }
            SegmentedListItem(
                onClick = { uri.openUri("$GITHUB/warpdrop") },
                shapes = ListItemDefaults.segmentedShapes(1, 2),
                colors = rowColors(),
                leadingContent = { Glyph(R.drawable.ic_code) },
                supportingContent = { Text("Warpdrop on GitHub") },
                trailingContent = { Glyph(R.drawable.ic_open_in_new, null) },
            ) { Text("Source code") }
        }

        SectionHeader("The developer")
        SegmentedListItem(
            onClick = { uri.openUri(GITHUB) },
            shapes = ListItemDefaults.segmentedShapes(0, 1),
            colors = rowColors(),
            leadingContent = { DeviceAvatar("Mohd Zaid") },
            supportingContent = { Text("@BioHazard786 on GitHub") },
            trailingContent = { Glyph(R.drawable.ic_open_in_new, null) },
        ) { Text("Mohd Zaid") }

        SectionHeader("Legal")
        RowGroup {
            SegmentedListItem(
                shapes = ListItemDefaults.segmentedShapes(0, 2),
                colors = rowColors(),
                leadingContent = { Glyph(R.drawable.ic_lock) },
                supportingContent = { Text("End-to-end encrypted. Nothing is stored on the server.") },
            ) { Text("Privacy") }
            SegmentedListItem(
                onClick = onLicenses,
                shapes = ListItemDefaults.segmentedShapes(1, 2),
                colors = rowColors(),
                leadingContent = { Glyph(R.drawable.ic_license) },
                supportingContent = { Text("Libraries Warpdrop is built on") },
            ) { Text("Open-source licenses") }
        }
    }
}

/** The launcher icon, name and version, centred like the top of Android's own "About" screens. */
@Composable
private fun AppHeader() = Column(Modifier.fillMaxWidth().padding(top = 8.dp), horizontalAlignment = Alignment.CenterHorizontally) {
    // painterResource can't draw an adaptive icon, so rebuild it from its layers
    Image(
        painterResource(R.drawable.ic_launcher_foreground), null,
        Modifier.size(88.dp).clip(RoundedCornerShape(percent = 30)).background(Color.Black),
    )
    Text("Warpdrop", style = MaterialTheme.typography.headlineSmall.copy(fontFamily = RoundedFontFamily), modifier = Modifier.padding(top = 12.dp))
    Text(
        "Version ${BuildConfig.VERSION_NAME}",
        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center,
    )
}

/** Every library in the APK and its license, collected at build time by the AboutLibraries Gradle plugin. */
@Composable
fun LicensesPage(onBack: () -> Unit) {
    val libraries by produceLibraries(R.raw.aboutlibraries)
    PageScaffold("Licenses", navigationIcon = { BackButton(onBack) }) { pad ->
        LibrariesContainer(libraries, Modifier.fillMaxSize(), contentPadding = pad)
    }
}
