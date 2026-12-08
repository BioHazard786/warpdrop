@file:OptIn(ExperimentalMaterial3ExpressiveApi::class)

package info.warplabs.warpdrop.ui.screens

import android.os.Build
import androidx.activity.compose.BackHandler
import androidx.annotation.DrawableRes
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import info.warplabs.warpdrop.AppController
import info.warplabs.warpdrop.BuildConfig
import info.warplabs.warpdrop.R
import info.warplabs.warpdrop.core.PairedDevice
import info.warplabs.warpdrop.core.Settings
import info.warplabs.warpdrop.core.ThemeMode
import info.warplabs.warpdrop.ui.*

@Composable
fun SettingsTab(controller: AppController) {
    val settings by controller.settings.collectAsState()
    var dialog by remember { mutableStateOf<String?>(null) }
    var pairDialog by remember { mutableStateOf<PairedDevice?>(null) }
    val save = controller::saveSettings
    // About and Licenses are pages pushed on top of Settings; back pops them one at a time.
    var page by rememberSaveable { mutableStateOf(Page.Settings) }
    BackHandler(page != Page.Settings) { page = if (page == Page.Licenses) Page.About else Page.Settings }

    AnimatedContent(page, transitionSpec = { fadeIn(tween(200)) togetherWith fadeOut(tween(120)) }, label = "page") { p ->
        when (p) {
            Page.About -> AboutPage(onBack = { page = Page.Settings }, onLicenses = { page = Page.Licenses })
            Page.Licenses -> LicensesPage(onBack = { page = Page.About })
            Page.Settings -> SettingsPage(controller, settings, save, openDialog = { dialog = it }, onAbout = { page = Page.About }, onPair = { pairDialog = it })
        }
    }

    // follow the stored pairing, so the switch reflects a change made in the dialog
    pairDialog?.let { open -> settings.pairs.firstOrNull { it.secret == open.secret } }?.let { p ->
        PairDialog(p, onDismiss = { pairDialog = null }, onAuto = { controller.setPairAuto(p, it) }) {
            controller.forgetPair(p); pairDialog = null
        }
    }

    when (dialog) {
        "server" -> ServerDialog(settings.server, onDismiss = { dialog = null }) { save(settings.copy(server = it)); dialog = null }
        "name" -> NameDialog(settings.deviceName, controller.defaultName, onDismiss = { dialog = null }) {
            save(settings.copy(deviceName = it)); dialog = null
        }
        "theme" -> ChoiceDialog("Theme", ThemeMode.entries, settings.theme, { it.label }, { dialog = null }) {
            save(settings.copy(theme = it)); dialog = null
        }
    }
}

private enum class Page { Settings, About, Licenses }

@Composable
private fun SettingsPage(
    controller: AppController, settings: Settings, save: (Settings) -> Unit, openDialog: (String) -> Unit, onAbout: () -> Unit,
    onPair: (PairedDevice) -> Unit,
) {
    TabScaffold("Settings") {
        // paired devices list each other on any network and send without a code
        Group("Paired devices", settings.pairs.map { p ->
            Item(R.drawable.ic_link, p.name, if (p.auto) "Accepts files without asking" else "Asks before receiving") { onPair(p) }
        } + listOfNotNull(
            if (settings.pairs.isEmpty()) Item(R.drawable.ic_smartphone, "Pair a device on this Wi-Fi", "Long-press it under Send, Nearby", onClick = null) else null,
            Item(R.drawable.ic_qr_code_scanner, "Pair with a code", "For a device on another network") { controller.pairWithCode() },
        ))
        Group("Connection", listOf(
            Item(R.drawable.ic_dns, "Server", settings.server.ifBlank { "drop.warplabs.info (default)" }) { openDialog("server") },
            Item(R.drawable.ic_sync_alt, "Always use relay", "Skip the direct connection. Slower, but works on strict networks.",
                trailing = { IconSwitch(settings.forceRelay) }) { save(settings.copy(forceRelay = !settings.forceRelay)) },
        ))
        Group("Appearance", listOfNotNull(
            Item(R.drawable.ic_brightness_6, "Theme", settings.theme.label) { openDialog("theme") },
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) Item(
                R.drawable.ic_palette, "Dynamic color", "Use colors from your wallpaper",
                trailing = { IconSwitch(settings.dynamicColor) },
            ) { save(settings.copy(dynamicColor = !settings.dynamicColor)) } else null,
        ))
        Group("About", listOf(
            Item(R.drawable.ic_smartphone, "Device name", controller.deviceName.collectAsState().value) { openDialog("name") },
            Item(R.drawable.ic_info, "About Warpdrop", "Version ${BuildConfig.VERSION_NAME}", onClick = onAbout),
        ))
    }
}

private class Item(
    @DrawableRes val icon: Int,
    val title: String,
    val subtitle: String?,
    val trailing: (@Composable () -> Unit)? = null,
    val onClick: (() -> Unit)?,
)

@Composable
private fun Group(title: String, rows: List<Item>) {
    SectionHeader(title)
    RowGroup {
        rows.forEachIndexed { i, r ->
            val shapes = ListItemDefaults.segmentedShapes(i, rows.size)
            val leading: @Composable () -> Unit = { Glyph(r.icon) }
            val supporting: (@Composable () -> Unit)? = r.subtitle?.let { { Text(it) } }
            if (r.onClick != null) SegmentedListItem(
                onClick = r.onClick, shapes = shapes, colors = rowColors(),
                leadingContent = leading, supportingContent = supporting, trailingContent = r.trailing,
            ) { Text(r.title) }
            else SegmentedListItem(
                shapes = shapes, colors = rowColors(),
                leadingContent = leading, supportingContent = supporting, trailingContent = r.trailing,
            ) { Text(r.title) }
        }
    }
}

@Composable
private fun <T> ChoiceDialog(title: String, options: List<T>, selected: T, label: (T) -> String, onDismiss: () -> Unit, onPick: (T) -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
        title = { Text(title) },
        text = {
            Column(Modifier.selectableGroup()) {
                options.forEach { o ->
                    Row(
                        Modifier.fillMaxWidth().height(56.dp).selectable(o == selected, onClick = { onPick(o) }, role = Role.RadioButton),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RadioButton(o == selected, null)
                        Spacer(Modifier.width(16.dp))
                        Text(label(o), style = MaterialTheme.typography.bodyLarge)
                    }
                }
            }
        },
    )
}

@Composable
private fun ServerDialog(current: String, onDismiss: () -> Unit, onSave: (String) -> Unit) {
    var server by remember { mutableStateOf(current) }
    AlertDialog(
        onDismissRequest = onDismiss,
        icon = { Glyph(R.drawable.ic_dns) },
        title = { Text("Server") },
        text = {
            OutlinedTextField(
                value = server,
                onValueChange = { server = it },
                placeholder = { Text("drop.warplabs.info") },
                supportingText = { Text("Leave empty for the hosted server, or enter your own.") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
            )
        },
        confirmButton = { TextButton(onClick = { onSave(server.trim()) }) { Text("Save") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

@Composable
private fun PairDialog(p: PairedDevice, onDismiss: () -> Unit, onAuto: (Boolean) -> Unit, onForget: () -> Unit) {
    var forgetting by remember { mutableStateOf(false) }
    AlertDialog(
        onDismissRequest = onDismiss,
        icon = { Glyph(R.drawable.ic_link) },
        title = { Text(if (forgetting) "Forget ${p.name}?" else p.name) },
        text = {
            if (forgetting) Text("It will only see this device on the same network again, and sends will ask for a code. You can pair again any time.")
            else Column {
                Text("Paired devices see each other on any network and send without a code.")
                Row(
                    Modifier.fillMaxWidth().padding(top = 16.dp).selectable(p.auto, onClick = { onAuto(!p.auto) }, role = Role.Switch),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("Accept its files without asking", Modifier.weight(1f))
                    IconSwitch(p.auto)
                }
            }
        },
        confirmButton = {
            if (forgetting) TextButton(onClick = onForget) { Text("Forget") }
            else TextButton(onClick = onDismiss) { Text("Done") }
        },
        dismissButton = {
            if (forgetting) TextButton(onClick = { forgetting = false }) { Text("Cancel") }
            else TextButton(onClick = { forgetting = true }) { Text("Forget") }
        },
    )
}

/** Blank restores the default name. Others see exactly what is typed here, so keep it short and plain. */
@Composable
private fun NameDialog(current: String, default: String, onDismiss: () -> Unit, onSave: (String) -> Unit) {
    var name by remember { mutableStateOf(current) }
    AlertDialog(
        onDismissRequest = onDismiss,
        icon = { Glyph(R.drawable.ic_smartphone) },
        title = { Text("Device name") },
        text = {
            OutlinedTextField(
                value = name,
                onValueChange = { name = it.take(MAX_NAME) },
                placeholder = { Text(default) },
                supportingText = { Text("What other devices see. Leave empty for the default.") },
                singleLine = true,
            )
        },
        confirmButton = { TextButton(onClick = { onSave(cleanName(name)) }) { Text("Save") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}
