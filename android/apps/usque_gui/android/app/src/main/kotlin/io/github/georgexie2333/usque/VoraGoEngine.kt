package io.github.georgexie2333.usque

import android.content.Context
import android.net.LocalServerSocket
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.ParcelFileDescriptor
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.InetSocketAddress
import java.net.Socket
import java.util.concurrent.atomic.AtomicBoolean

internal object VoraGoEngine {
    private const val FLUTTER_PREFS = "FlutterSharedPreferences"
    private const val KEY_GO_WG_ENABLED = "flutter.vora_go_wg_enabled"
    private const val DAEMON_HOST = "127.0.0.1"
    private const val DAEMON_PORT = 19808

    private val active = AtomicBoolean(false)
    private val underlayActive = AtomicBoolean(false)
    private val lock = Any()

    @Volatile
    private var daemonProcess: Process? = null

    @Volatile
    private var protectServer: LocalServerSocket? = null

    @Volatile
    private var protectBindSocket: LocalSocket? = null

    @Volatile
    private var currentVpnService: UsqueVpnService? = null

    fun isActive(): Boolean = active.get()

    /**
     * Use the Windows-parity Go WARP WireGuard + endpoint speed-ranking core when
     * enabled (default true on Go-Core builds) and the profile is direct WARP or
     * HTTP/SOCKS5 chained exit (leaving VPN Gate / Proton on Rust; Psiphon uses
     * startUnderlay + attachPsiphonTun explicitly).
     */
    fun shouldHandle(
        context: Context,
        profileJson: String,
    ): Boolean {
        val bin = File(context.applicationInfo.nativeLibraryDir, "libvoracore.so")
        if (!bin.isFile) return false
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
        if (!ensureDaemonRunning(configDir, vpnService)) {
            return NativeEngine.ERROR_NOT_LINKED
        }
        val cfg = buildTunnelConfig(profileJson, configDir)
        android.util.Log.i("VoraGoCore", "start tunFd=$tunFd cfg=${cfg.optString("mtu")} chain=${cfg.has("chain_exit")}")
        val tunSockFile = startTunFdHandoff(configDir, tunFd)
        val req =
            JSONObject().apply {
                put("config_json", cfg.toString())
                put("config_dir", configDir.absolutePath)
                if (tunSockFile != null) put("tun_sock", tunSockFile.absolutePath)
            }
        val raw = httpPostJson("/start", req.toString(), timeoutMs = 28_000)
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
        httpPort: Int = 8080,
        socksPort: Int = 1080,
    ): Boolean {
        if (!ensureDaemonRunning(configDir, vpnService)) return false
        val cfg =
            JSONObject().apply {
                put("mtu", 1280)
                put("http_port", httpPort)
                put("socks_port", socksPort)
                put("speed_probe", true)
            }
        val req =
            JSONObject().apply {
                put("config_json", cfg.toString())
                put("config_dir", configDir.absolutePath)
            }
        android.util.Log.i("VoraGoCore", "startUnderlay (out-of-process WARP proxy-only http=$httpPort socks=$socksPort)")
        val raw = httpPostJson("/start", req.toString(), timeoutMs = 25_000)
        android.util.Log.i("VoraGoCore", "startUnderlay result=$raw")
        val ok = runCatching { JSONObject(raw).optString("state") == "connected" }.getOrDefault(false)
        underlayActive.set(ok)
        return ok
    }

    fun reprotect() {
        if (!underlayActive.get() && !active.get()) return
        runCatching {
            val raw = httpPostJson("/reprotect", "{}", timeoutMs = 3_000)
            android.util.Log.i("VoraGoCore", "reprotect result=$raw")
        }
    }

    fun attachPsiphonTun(
        tunFd: Int,
        psiphonSocksPort: Int,
        configDir: File,
    ): Int {
        val tunSockFile = startTunFdHandoff(configDir, tunFd)
        val req =
            JSONObject().apply {
                put("mtu", 1280)
                put("psiphon_port", psiphonSocksPort)
                if (tunSockFile != null) put("tun_sock", tunSockFile.absolutePath)
            }
        val raw = httpPostJson("/attach_psiphon", req.toString(), timeoutMs = 10_000)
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
        if (!wasActive && !wasUnderlay && daemonProcess == null) return true
        runCatching { httpPostJson("/stop", "{}", timeoutMs = 2_000) }
        synchronized(lock) {
            runCatching { daemonProcess?.destroy() }
            daemonProcess = null
            runCatching { protectServer?.close() }
            protectServer = null
            runCatching { protectBindSocket?.close() }
            protectBindSocket = null
            currentVpnService = null
        }
        return true
    }

    fun snapshotJson(): String {
        val raw =
            if (active.get()) {
                runCatching { httpGet("/status", timeoutMs = 1_500) }
                    .getOrDefault("""{"state":"disconnected"}""")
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
            out.put("active_frontends", JSONArray(listOf("http", "socks5")))
            out.put("active_listeners", JSONArray(listOf("127.0.0.1:8080", "127.0.0.1:1080")))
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

    private fun ensureDaemonRunning(
        configDir: File,
        vpnService: UsqueVpnService,
    ): Boolean {
        synchronized(lock) {
            currentVpnService = vpnService
            val existing = daemonProcess
            if (existing != null && existing.isAlive && isDaemonHealthy()) {
                return true
            }
            runCatching { existing?.destroy() }
            daemonProcess = null
            runCatching { protectServer?.close() }
            protectServer = null
            runCatching { protectBindSocket?.close() }
            protectBindSocket = null

            val bin = File(vpnService.applicationInfo.nativeLibraryDir, "libvoracore.so")
            if (!bin.isFile) return false
            configDir.mkdirs()

            val protectFile = File(configDir, "vora_protect.sock")
            if (protectFile.exists()) protectFile.delete()
            val bindSock = LocalSocket()
            bindSock.bind(LocalSocketAddress(protectFile.absolutePath, LocalSocketAddress.Namespace.FILESYSTEM))
            val server = LocalServerSocket(bindSock.fileDescriptor)
            protectBindSocket = bindSock
            protectServer = server

            Thread(
                {
                    while (!Thread.currentThread().isInterrupted) {
                        val client =
                            try {
                                server.accept()
                            } catch (_: Exception) {
                                break
                            }
                        try {
                            client.inputStream.read()
                            val fds = client.ancillaryFileDescriptors
                            var ok = false
                            val svc = currentVpnService
                            if (svc != null && fds != null && fds.isNotEmpty()) {
                                val pfd = ParcelFileDescriptor.dup(fds[0])
                                try {
                                    ok = svc.protect(pfd.fd)
                                } finally {
                                    pfd.close()
                                }
                            }
                            client.outputStream.write(if (ok) 1 else 0)
                            client.outputStream.flush()
                        } catch (_: Exception) {
                            // Best-effort single protect call
                        } finally {
                            runCatching { client.close() }
                        }
                    }
                },
                "vora-protect-server",
            ).apply {
                isDaemon = true
                start()
            }

            val pb =
                ProcessBuilder(
                    bin.absolutePath,
                    "-listen",
                    "127.0.0.1:19808",
                    "-protect",
                    protectFile.absolutePath,
                ).redirectErrorStream(true)
            pb.environment()["SSL_CERT_DIR"] = "/apex/com.android.conscrypt/cacerts:/system/etc/security/cacerts"
            val proc = pb.start()
            daemonProcess = proc

            repeat(25) {
                if (!proc.isAlive) return false
                if (isDaemonHealthy()) return true
                Thread.sleep(80)
            }
            return isDaemonHealthy()
        }
    }

    private fun startTunFdHandoff(
        configDir: File,
        tunFd: Int,
    ): File? {
        if (tunFd < 0) return null
        configDir.mkdirs()
        val tunFile = File(configDir, "vora_tun_${System.nanoTime()}.sock")
        if (tunFile.exists()) tunFile.delete()
        val bindSock = LocalSocket()
        bindSock.bind(LocalSocketAddress(tunFile.absolutePath, LocalSocketAddress.Namespace.FILESYSTEM))
        val server = LocalServerSocket(bindSock.fileDescriptor)
        val pfd = ParcelFileDescriptor.fromFd(tunFd)
        Thread(
            {
                try {
                    val client = server.accept()
                    try {
                        client.setFileDescriptorsForSend(arrayOf(pfd.fileDescriptor))
                        client.outputStream.write(1)
                        client.outputStream.flush()
                    } finally {
                        runCatching { client.close() }
                    }
                } catch (_: Exception) {
                    // Handshake timed out or cancelled
                } finally {
                    runCatching { pfd.close() }
                    runCatching { server.close() }
                    runCatching { bindSock.close() }
                    runCatching { tunFile.delete() }
                }
            },
            "vora-tun-handoff",
        ).apply {
            isDaemon = true
            start()
        }
        return tunFile
    }

    private fun isDaemonHealthy(): Boolean =
        runCatching {
            httpGet("/health", timeoutMs = 600).trim() == "ok"
        }.getOrDefault(false)

    // Raw loopback TCP socket bypasses Android's NetworkSecurityConfig cleartext
    // restriction on HttpURLConnection (targetSdk 36 blocks http://127.0.0.1).
    private fun httpGet(
        path: String,
        timeoutMs: Int,
    ): String {
        Socket().use { sock ->
            sock.connect(InetSocketAddress(DAEMON_HOST, DAEMON_PORT), timeoutMs)
            sock.soTimeout = timeoutMs
            val req = "GET $path HTTP/1.1\r\nHost: $DAEMON_HOST:$DAEMON_PORT\r\nConnection: close\r\n\r\n"
            sock.getOutputStream().write(req.toByteArray(Charsets.UTF_8))
            sock.getOutputStream().flush()
            val raw = sock.getInputStream().bufferedReader(Charsets.UTF_8).use { it.readText() }
            val idx = raw.indexOf("\r\n\r\n")
            return if (idx >= 0) raw.substring(idx + 4) else raw
        }
    }

    private fun httpPostJson(
        path: String,
        body: String,
        timeoutMs: Int,
    ): String =
        runCatching {
            val payload = body.toByteArray(Charsets.UTF_8)
            Socket().use { sock ->
                sock.connect(InetSocketAddress(DAEMON_HOST, DAEMON_PORT), 5_000)
                sock.soTimeout = timeoutMs
                val hdr =
                    "POST $path HTTP/1.1\r\n" +
                        "Host: $DAEMON_HOST:$DAEMON_PORT\r\n" +
                        "Content-Type: application/json\r\n" +
                        "Content-Length: ${payload.size}\r\n" +
                        "Connection: close\r\n\r\n"
                val out = sock.getOutputStream()
                out.write(hdr.toByteArray(Charsets.UTF_8))
                out.write(payload)
                out.flush()
                val raw = sock.getInputStream().bufferedReader(Charsets.UTF_8).use { it.readText() }
                val idx = raw.indexOf("\r\n\r\n")
                if (idx >= 0) raw.substring(idx + 4) else raw
            }
        }.getOrDefault("""{"state":"error","error":"daemon request failed"}""")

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
}
