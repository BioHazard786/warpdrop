package info.warplabs.warpdrop

import android.content.Context
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import info.warplabs.warpdrop.core.PairedDevice
import info.warplabs.warpdrop.core.Settings
import info.warplabs.warpdrop.core.SettingsStore
import info.warplabs.warpdrop.core.ThemeMode
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.map
import org.json.JSONArray
import org.json.JSONObject

private val Context.dataStore by preferencesDataStore("settings")

class DataStoreSettings(private val context: Context) : SettingsStore {
    private val server = stringPreferencesKey("server")
    private val relay = booleanPreferencesKey("force_relay")
    private val theme = stringPreferencesKey("theme")
    private val dynamic = booleanPreferencesKey("dynamic_color")
    private val visible = booleanPreferencesKey("nearby_visible")
    private val name = stringPreferencesKey("device_name")
    // shortcut: pairing secrets sit in the app's private DataStore, like the rest of its data; wrap them with an
    // Android Keystore key if the threat model ever includes a rooted or backed-up device
    private val pairs = stringPreferencesKey("pairs")

    override val settings: Flow<Settings> = context.dataStore.data.map {
        Settings(
            server = it[server] ?: "",
            forceRelay = it[relay] ?: false,
            theme = it[theme]?.let { t -> ThemeMode.entries.firstOrNull { m -> m.name == t } } ?: ThemeMode.System,
            dynamicColor = it[dynamic] ?: true,
            nearbyVisible = it[visible] ?: true,
            deviceName = it[name] ?: "",
            pairs = it[pairs]?.let(::parsePairs) ?: emptyList(),
        )
    }

    override suspend fun save(settings: Settings) {
        context.dataStore.edit {
            it[server] = settings.server
            it[relay] = settings.forceRelay
            it[theme] = settings.theme.name
            it[dynamic] = settings.dynamicColor
            it[visible] = settings.nearbyVisible
            it[name] = settings.deviceName
            it[pairs] = pairsJson(settings.pairs)
        }
    }
}

/** The same JSON the Go core's SetPairs takes. Entries that don't parse are dropped. */
internal fun parsePairs(json: String): List<PairedDevice> = runCatching {
    val a = JSONArray(json)
    (0 until a.length()).mapNotNull { i ->
        val o = a.optJSONObject(i) ?: return@mapNotNull null
        val secret = o.optString("secret")
        if (!Regex("^[0-9a-f]{64}$").matches(secret)) null
        else PairedDevice(secret, o.optString("name", "device"), o.optBoolean("auto"), o.optLong("added"))
    }
}.getOrDefault(emptyList())

internal fun pairsJson(pairs: List<PairedDevice>): String = JSONArray(pairs.map { p ->
    JSONObject().put("secret", p.secret).put("name", p.name).put("auto", p.auto).put("added", p.added)
}).toString()
