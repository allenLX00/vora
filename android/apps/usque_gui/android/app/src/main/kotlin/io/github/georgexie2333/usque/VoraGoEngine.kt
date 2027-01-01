package io.github.georgexie2333.usque

import android.content.Context
import org.json.JSONObject
import voracore.SocketProtector
import voracore.Voracore
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean

internal object VoraGoEngine {
    private const val FLUTTER_PREFS = "FlutterSharedPreferences"
    private const val KEY_GO_WG_ENABLED = "flutter.vora_go_wg_enabled"
    private val active = AtomicBoolean(false)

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
        val cfg = buildTunnelConfig(profileJson, configDir)
        val protector =
            SocketProtector { fd ->
                vpnService.protect(fd.toInt())
            }
        val raw = Voracore.startTunnel(tunFd.toLong(), cfg.toString(), configDir.absolutePath, protector)
        return try {
            val st = JSONObject(raw)
            if (st.optString("state") == "connected") {
                active.set(true)
                NativeEngine.OK
            } else {
                active.set(false)
                -1
            }
        } catch (_: Exception) {
            active.set(false)
            -1
        }
    }

    fun stop(): Boolean {
        if (!active.getAndSet(false)) return true
        return try {
            Voracore.stopTunnel()
            true
        } catch (_: Exception) {
            false
        }
    }

    fun snapshotJson(): String {
        val raw =
            try {
                Voracore.getStatusJSON()
            } catch (_: Exception) {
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
        out.put("rx_bytes", st.optLong("rx_bytes", 0L))
        out.put("tx_bytes", st.optLong("tx_bytes", 0L))
        out.put("rx_bps", st.optLong("rx_bps", 0L))
        out.put("tx_bps", st.optLong("tx_bps", 0L))
        out.put("rtt_ms", st.optLong("rtt_ms", 0L))
        val exitIp = st.optString("exit_ip", "")
        if (exitIp.isNotEmpty()) {
            out.put("exit_ip", exitIp)
            out.put("exit_ipv4", exitIp)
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
        cfg.put("mtu", 1400)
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
}
