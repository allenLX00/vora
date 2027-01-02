package io.github.georgexie2333.usque

import android.content.Context
import android.net.VpnService
import org.json.JSONObject
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean

internal object VoraGoEngine {
    private const val FLUTTER_PREFS = "FlutterSharedPreferences"
    private const val KEY_GO_WG_ENABLED = "flutter.vora_go_wg_enabled"
    private val active = AtomicBoolean(false)
    private val underlayActive = AtomicBoolean(false)

    private val libraryLoaded: Boolean =
        try {
            System.loadLibrary("voracore")
            true
        } catch (_: UnsatisfiedLinkError) {
            false
        }

    fun isActive(): Boolean = active.get()

    /**
     * Use the Windows-parity Go WARP WireGuard + endpoint speed-ranking core when
     * enabled (default true on Go-Core builds) and the profile is direct WARP or
     * HTTP/SOCKS5 chained exit (leaving VPN Gate / Proton / Psiphon on Rust).
     */
    fun shouldHandle(
        context: Context,
        profileJson: String,
    ): Boolean {
        if (!libraryLoaded) return false
        val prefs = context.getSharedPreferences(FLUTTER_PREFS, Context.MODE_PRIVATE)
        val enabled = prefs.getBoolean(KEY_GO_WG_ENABLED, true)
        if (!enabled) return false
        return try {
            val obj = JSONObject(profileJson)
            val chain = obj.optJSONObject("chain_exit")
            val chainEnabled = chain?.optBoolean("enabled") == true
            val source = chain?.optString("source").orEmpty()
            val vpnGateEnabled = obj.optJSONObject("vpn_gate")?.optBoolean("enabled") == true
            if (vpnGateEnabled) return false
            if (!chainEnabled) return true
            source in setOf("http_proxy", "socks5_proxy")
        } catch (_: Exception) {
            false
        }
    }

    fun start(
        tunFd: Int,
        profileJson: String,
        configDir: File,
        vpnService: UsqueVpnService,
    ): Int {
        if (!libraryLoaded) return NativeEngine.ERROR_NOT_LINKED
        val cfg = buildTunnelConfig(profileJson, configDir)
        android.util.Log.i("VoraGoCore", "start tunFd=$tunFd cfg=${cfg.optString("mtu")} chain=${cfg.has("chain_exit")}")
        val raw = nativeStartTunnel(tunFd, cfg.toString(), configDir.absolutePath, vpnService)
        android.util.Log.i("VoraGoCore", "start result=$raw")
        return try {
            val st = JSONObject(raw)
            if (st.optString("state") == "connected") {
                active.set(true)
                NativeEngine.OK
            } else {
                active.set(false)
                NativeEngine.ERROR_TRANSPORT_FAILURE
            }
        } catch (_: Exception) {
            active.set(false)
            NativeEngine.ERROR_TRANSPORT_FAILURE
        }
    }

    fun startUnderlay(
        configDir: File,
        vpnService: UsqueVpnService,
    ): Boolean {
        if (!libraryLoaded) return false
        val cfg = JSONObject()
        cfg.put("mtu", 1280)
        cfg.put("http_port", 8080)
        cfg.put("socks_port", 1080)
        cfg.put("speed_probe", true)
        android.util.Log.i("VoraGoCore", "startUnderlay (WARP proxy-only for Psiphon)")
        val raw = nativeStartTunnel(-1, cfg.toString(), configDir.absolutePath, vpnService)
        android.util.Log.i("VoraGoCore", "startUnderlay result=$raw")
        val ok = runCatching { JSONObject(raw).optString("state") == "connected" }.getOrDefault(false)
        underlayActive.set(ok)
        return ok
    }

    fun attachPsiphonTun(
        tunFd: Int,
        psiphonSocksPort: Int,
    ): Int {
        if (!libraryLoaded) return NativeEngine.ERROR_NOT_LINKED
        val raw = nativeAttachPsiphonTun(tunFd, 1280, psiphonSocksPort)
        android.util.Log.i("VoraGoCore", "attachPsiphonTun port=$psiphonSocksPort result=$raw")
        return try {
            val st = JSONObject(raw)
            if (st.optString("state") == "connected") {
                active.set(true)
                NativeEngine.OK
            } else {
                active.set(false)
                NativeEngine.ERROR_TRANSPORT_FAILURE
            }
        } catch (_: Exception) {
            active.set(false)
            NativeEngine.ERROR_TRANSPORT_FAILURE
        }
    }

    fun stop(): Boolean {
        val wasActive = active.getAndSet(false)
        val wasUnderlay = underlayActive.getAndSet(false)
        if (!wasActive && !wasUnderlay) return true
        if (!libraryLoaded) return true
        return try {
            nativeStopTunnel()
            true
        } catch (_: Exception) {
            false
        }
    }

    fun scanWarpEndpoints(
        configDir: File,
        vpnService: UsqueVpnService,
        maxCandidates: Int = 48,
    ): String {
        if (!libraryLoaded) return """{"endpoints":[],"count":0,"error":"libvoracore not loaded"}"""
        return runCatching {
            nativeScanWarpEndpoints(configDir.absolutePath, vpnService, maxCandidates)
        }.getOrDefault("""{"endpoints":[],"count":0}""")
    }

    fun snapshotJson(): String {
        val raw =
            if (libraryLoaded) {
                runCatching { nativeGetStatusJson() }.getOrDefault("""{"state":"disconnected"}""")
            } else {
                """{"state":"disconnected"}"""
            }
        val st = runCatching { JSONObject(raw) }.getOrElse { JSONObject() }
        val state = st.optString("state", "disconnected")
        val phase =
            when (state) {
                "connected" -> "connected"
                "connecting" -> "connectingH3"
                "error" -> "error"
                else -> "disconnected"
            }
        val out = JSONObject()
        out.put("phase", phase)
        out.put("state", phase)
        out.put("transport", "wireguard")
        out.put("tunnel_ipv4_available", state == "connected")
        out.put("tunnel_ipv6_available", false)
        val rxBytes = st.optLong("rx_bytes", 0L)
        val txBytes = st.optLong("tx_bytes", 0L)
        val rxBps = st.optLong("rx_bps", 0L)
        val txBps = st.optLong("tx_bps", 0L)
        out.put("downloaded_bytes", rxBytes)
        out.put("uploaded_bytes", txBytes)
        out.put("download_bytes_per_second", rxBps)
        out.put("upload_bytes_per_second", txBps)
        out.put("rx_bytes", rxBytes)
        out.put("tx_bytes", txBytes)
        out.put("rx_bps", rxBps)
        out.put("tx_bps", txBps)
        out.put("rtt_ms", st.optLong("rtt_ms", 0L))
        if (state == "connected") {
            out.put("active_frontends", org.json.JSONArray(listOf("http", "socks5")))
            out.put("active_listeners", org.json.JSONArray(listOf("127.0.0.1:8080", "127.0.0.1:1080")))
        }
        val exitIp = st.optString("exit_ip", "")
        if (exitIp.isNotEmpty()) {
            out.put("exit_ip", exitIp)
            out.put("exit_ipv4", exitIp)
        }
        val exitCountry = st.optString("exit_country", "")
        if (exitCountry.isNotEmpty()) {
            out.put("exit_country", exitCountry)
        }
        val exitCountryCode = st.optString("exit_country_code", "")
        if (exitCountryCode.isNotEmpty()) {
            out.put("exit_country_code", exitCountryCode)
        }
        val exitCity = st.optString("exit_city", "")
        if (exitCity.isNotEmpty()) {
            out.put("exit_city", exitCity)
        }
        val ep = st.optString("active_endpoint", "")
        if (ep.isNotEmpty()) {
            out.put("endpoint", ep)
            out.put("active_endpoint", ep)
        }
        val err = st.optString("error", "")
        if (err.isNotEmpty()) {
            out.put("error", err)
        }
        return out.toString()
    }

    private fun buildTunnelConfig(
        profileJson: String,
        configDir: File,
    ): JSONObject {
        val cfg = JSONObject()
        cfg.put("mtu", 1280)
        cfg.put("http_port", 8080)
        cfg.put("socks_port", 1080)
        cfg.put("speed_probe", true)

        val profile = runCatching { JSONObject(profileJson) }.getOrElse { JSONObject() }
        val chain = profile.optJSONObject("chain_exit")
        if (chain != null && chain.optBoolean("enabled")) {
            val source = chain.optString("source")
            val profileId = chain.optString("profile_id")
            if (source in setOf("http_proxy", "socks5_proxy") && profileId.isNotEmpty()) {
                loadSealedProxyExit(configDir, profileId, source)?.let { exitObj ->
                    cfg.put("chain_exit", exitObj)
                }
            }
        }
        return cfg
    }

    private fun loadSealedProxyExit(
        configDir: File,
        profileId: String,
        source: String,
    ): JSONObject? {
        val file = File(File(configDir, "chain-profiles"), "$profileId.profile")
        if (!file.isFile) return null
        val ciphertext = runCatching { file.readBytes() }.getOrNull() ?: return null
        val plaintext = runCatching { ChainProfileCipher.open(profileId, ciphertext) }.getOrNull() ?: return null
        return try {
            val record = JSONObject(String(plaintext, Charsets.UTF_8))
            val secrets = record.optJSONObject("secrets") ?: return null
            val proxy = secrets.optJSONObject("proxy") ?: return null
            val exitObj = JSONObject()
            exitObj.put("protocol", if (source == "http_proxy") "http" else "socks5")
            exitObj.put("host", proxy.optString("host"))
            exitObj.put("port", proxy.optInt("port"))
            if (proxy.optString("auth_mode") == "username_password") {
                exitObj.put("username", secrets.optString("username"))
                exitObj.put("password", secrets.optString("password"))
            }
            exitObj
        } catch (_: Exception) {
            null
        } finally {
            plaintext.fill(0)
        }
    }

    @JvmStatic
    private external fun nativeStartTunnel(
        tunFd: Int,
        configJson: String,
        configDir: String,
        vpnService: VpnService,
    ): String

    @JvmStatic
    private external fun nativeStopTunnel()

    @JvmStatic
    private external fun nativeGetStatusJson(): String

    @JvmStatic
    private external fun nativeScanWarpEndpoints(
        configDir: String,
        vpnService: VpnService,
        maxCandidates: Int,
    ): String

    @JvmStatic
    private external fun nativeAttachPsiphonTun(
        tunFd: Int,
        mtu: Int,
        psiphonPort: Int,
    ): String
}
