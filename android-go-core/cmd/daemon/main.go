package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	voracore "github.com/allenLX00/vora/android-go-core"
)

type unixProtector struct {
	sockPath string
}

// Protect passes fd to Android UsqueVpnService over a Unix domain socket via
// SCM_RIGHTS so VpnService.protect(fd) protects the socket without loading Go
// in-process alongside Psiphon's libgojni.so.
func (p *unixProtector) Protect(fd int) bool {
	if p.sockPath == "" {
		return false
	}
	conn, err := net.DialTimeout("unix", p.sockPath, 2*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	uconn, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	_ = uconn.SetDeadline(time.Now().Add(2 * time.Second))
	rights := syscall.UnixRights(fd)
	if _, _, err := uconn.WriteMsgUnix([]byte{1}, rights, nil); err != nil {
		return false
	}
	var resp [1]byte
	if _, err := io.ReadFull(uconn, resp[:]); err != nil {
		return false
	}
	return resp[0] == 1
}

// receiveTunFd connects to Android's one-shot tun Unix socket and receives a
// freshly kernel-duplicated tun0 file descriptor via SCM_RIGHTS (zero fdsan conflict).
func receiveTunFd(sockPath string) (int, error) {
	conn, err := net.DialTimeout("unix", sockPath, 3*time.Second)
	if err != nil {
		return -1, fmt.Errorf("dial tun sock: %w", err)
	}
	defer conn.Close()
	uconn, ok := conn.(*net.UnixConn)
	if !ok {
		return -1, fmt.Errorf("not a unix conn")
	}
	_ = uconn.SetDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 16)
	oob := make([]byte, syscall.CmsgSpace(4))
	_, oobn, _, _, err := uconn.ReadMsgUnix(buf, oob)
	if err != nil {
		return -1, fmt.Errorf("read tun scm_rights: %w", err)
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return -1, err
	}
	for _, m := range msgs {
		fds, err := syscall.ParseUnixRights(&m)
		if err == nil && len(fds) > 0 {
			return fds[0], nil
		}
	}
	return -1, fmt.Errorf("no fd received")
}

func main() {
	// On Android, GOOS=linux static binaries do not know about /apex/com.android.conscrypt/cacerts
	// unless SSL_CERT_DIR is set before the first crypto/x509 system roots load.
	if os.Getenv("SSL_CERT_DIR") == "" {
		_ = os.Setenv("SSL_CERT_DIR", "/apex/com.android.conscrypt/cacerts:/system/etc/security/cacerts")
	}
	listenAddr := flag.String("listen", "127.0.0.1:19808", "control HTTP listen address")
	protectSock := flag.String("protect", "", "Android LocalServerSocket path for VpnService.protect")
	flag.Parse()

	protector := &unixProtector{sockPath: *protectSock}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	mux.HandleFunc("/reprotect", func(w http.ResponseWriter, r *http.Request) {
		voracore.ReprotectTunnel()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ConfigJSON string `json:"config_json"`
			ConfigDir  string `json:"config_dir"`
			TunSock    string `json:"tun_sock"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		tunFd := -1
		if req.TunSock != "" {
			fd, err := receiveTunFd(req.TunSock)
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"state":"error","error":%q}`, err.Error())
				return
			}
			tunFd = fd
		}
		res := voracore.StartTunnel(tunFd, req.ConfigJSON, req.ConfigDir, protector)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(res))
	})

	mux.HandleFunc("/attach_psiphon", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TunSock     string `json:"tun_sock"`
			MTU         int    `json:"mtu"`
			PsiphonPort int    `json:"psiphon_port"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		tunFd := -1
		if req.TunSock != "" {
			fd, err := receiveTunFd(req.TunSock)
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"state":"error","error":%q}`, err.Error())
				return
			}
			tunFd = fd
		}
		res := voracore.AttachPsiphonTun(tunFd, req.MTU, req.PsiphonPort)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(res))
	})

	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		voracore.StopTunnel()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"state":"disconnected"}`))
	})

	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(voracore.GetStatusJSON()))
	})

	srv := &http.Server{
		Addr:    *listenAddr,
		Handler: mux,
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "vora daemon error: %v\n", err)
		os.Exit(1)
	}
}
