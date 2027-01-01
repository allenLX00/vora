#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"
APP_DIR="$DIST_DIR/XEHN.app"
CONTENTS_DIR="$APP_DIR/Contents"
MACOS_DIR="$CONTENTS_DIR/MacOS"
RES_DIR="$CONTENTS_DIR/Resources"
CORE_DIR="$RES_DIR/core"
LIC_DIR="$RES_DIR/licenses"

APP_VERSION="4.6.18"
MIHOMO_VERSION="v1.19.34"
ZIP_NAME="XEHN-v${APP_VERSION}-macos-arm64.zip"
BUILD_STAMP="$(date -u +%Y%m%d-%H%M)"

if [ -d "/home/antigravity/.local/go1.26/bin" ]; then
  export PATH="/home/antigravity/.local/go1.26/bin:$PATH"
fi
export GOTOOLCHAIN=local

echo "[1/7] Preparing bundle directories under $APP_DIR ..."
rm -rf "$APP_DIR" "$DIST_DIR/$ZIP_NAME" "$DIST_DIR/README-macOS.txt" "$DIST_DIR/SHA256SUMS.txt"
mkdir -p "$MACOS_DIR" "$CORE_DIR" "$LIC_DIR"

echo "[2/7] Downloading mihomo darwin-arm64 ($MIHOMO_VERSION)..."
MIHOMO_GZ="$DIST_DIR/mihomo-darwin-arm64.gz"
curl -fL --retry 3 --connect-timeout 15 -o "$MIHOMO_GZ" \
  "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/mihomo-darwin-arm64-${MIHOMO_VERSION}.gz"
gzip -dc "$MIHOMO_GZ" > "$CORE_DIR/mihomo"
rm -f "$MIHOMO_GZ"
chmod 0755 "$CORE_DIR/mihomo"

download_geo() {
  local name="$1"
  local min_bytes=524288
  local urls=(
    "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/${name}"
    "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/${name}"
    "https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/${name}"
  )
  local dest="$CORE_DIR/$name"
  for u in "${urls[@]}"; do
    echo "      Fetching $name from $u ..."
    if curl -fL --retry 2 --connect-timeout 15 -o "$dest.tmp" "$u"; then
      local sz
      sz="$(wc -c < "$dest.tmp")"
      if [ "$sz" -ge "$min_bytes" ]; then
        mv "$dest.tmp" "$dest"
        chmod 0644 "$dest"
        return 0
      fi
    fi
    rm -f "$dest.tmp"
  done
  echo "ERROR: failed to download valid $name (>= $min_bytes bytes)" >&2
  exit 1
}

echo "[3/7] Downloading Geo databases & staging Psiphon config..."
download_geo "geosite.dat"
download_geo "geoip.metadb"
if [ -n "${PSIPHON_CONFIG:-}" ] && [ -s "$PSIPHON_CONFIG" ]; then
  cp "$PSIPHON_CONFIG" "$CORE_DIR/client.config"
  chmod 0600 "$CORE_DIR/client.config"
elif [ -s "$ROOT_DIR/core/client.config" ]; then
  cp "$ROOT_DIR/core/client.config" "$CORE_DIR/client.config"
  chmod 0600 "$CORE_DIR/client.config"
else
  UPSTREAM_ZIP="$DIST_DIR/xehn-upstream-psiphon-plana.zip"
  if curl -fL --retry 3 --connect-timeout 15 -o "$UPSTREAM_ZIP" "https://github.com/hezhanleiok/xehn/releases/download/v1.0.4/XEHN.1.0.4.zip"; then
    python3 - "$UPSTREAM_ZIP" "$CORE_DIR" <<'PYEOF'
import os, sys, zipfile
zip_path, core_dir = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(zip_path) as zf:
    for name in zf.namelist():
        base = name.replace("\\", "/").rsplit("/", 1)[-1]
        if base == "client.config":
            dst = os.path.join(core_dir, "client.config")
            with open(dst, "wb") as f:
                f.write(zf.read(name))
            os.chmod(dst, 0o600)
        elif base == "server_list.dat":
            dst = os.path.join(core_dir, "server_list.dat")
            with open(dst, "wb") as f:
                f.write(zf.read(name))
            os.chmod(dst, 0o644)
PYEOF
    rm -f "$UPSTREAM_ZIP"
  fi
fi

echo "[4/7] Generating multi-resolution AppIcon.icns ..."
python3 - "$ROOT_DIR/webui/assets/branding/xehn-appicon.png" "$RES_DIR/AppIcon.icns" <<'PYEOF'
import io
import struct
import sys
from PIL import Image

src_path, dst_path = sys.argv[1], sys.argv[2]
base = Image.open(src_path).convert("RGBA")

# Standard macOS PNG icon chunks (128, 256, 512, 1024 px)
chunks = [
    (b"ic07", 128),
    (b"ic08", 256),
    (b"ic09", 512),
    (b"ic10", 1024),
]

body = bytearray()
for tag, size in chunks:
    im = base.resize((size, size), Image.Resampling.LANCZOS)
    buf = io.BytesIO()
    im.save(buf, format="PNG", optimize=True)
    png = buf.getvalue()
    body += tag + struct.pack(">I", len(png) + 8) + png

header = b"icns" + struct.pack(">I", len(body) + 8)
with open(dst_path, "wb") as f:
    f.write(header)
    f.write(body)
PYEOF
chmod 0644 "$RES_DIR/AppIcon.icns"

echo "[5/7] Cross-compiling darwin/arm64 binary ..."
(
  cd "$ROOT_DIR"
  env CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${APP_VERSION} -X main.buildStamp=${BUILD_STAMP} -X github.com/xhwarp/warp-client/internal/core.BundledCoreVersion=${MIHOMO_VERSION}" \
    -o "$MACOS_DIR/xehn" .
)
chmod 0755 "$MACOS_DIR/xehn"

echo "[6/7] Writing Info.plist, licenses, and README-macOS.txt ..."
cat > "$CONTENTS_DIR/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>XEHN</string>
	<key>CFBundleDisplayName</key>
	<string>XEHN</string>
	<key>CFBundleIdentifier</key>
	<string>io.xehn.client</string>
	<key>CFBundleExecutable</key>
	<string>xehn</string>
	<key>CFBundleIconFile</key>
	<string>AppIcon</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleVersion</key>
	<string>${APP_VERSION}</string>
	<key>CFBundleShortVersionString</key>
	<string>${APP_VERSION}</string>
	<key>LSMinimumSystemVersion</key>
	<string>12.0</string>
	<key>LSArchitecturePriority</key>
	<array>
		<string>arm64</string>
	</array>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.utilities</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsLocalNetworking</key>
		<true/>
	</dict>
</dict>
</plist>
EOF
chmod 0644 "$CONTENTS_DIR/Info.plist"

cp "$ROOT_DIR/THIRD_PARTY_NOTICES.md" "$LIC_DIR/"
cp "$ROOT_DIR/third_party/GPL-3.0.txt" "$LIC_DIR/"
cp "$ROOT_DIR/webui/assets/licenses/usque-app-LICENSE.md" "$LIC_DIR/"
cp "$ROOT_DIR/webui/assets/fonts/OFL-"*.txt "$LIC_DIR/"

cat > "$DIST_DIR/README-macOS.txt" <<EOF
XEHN for macOS (Apple Silicon arm64) v${APP_VERSION}
=====================================================

[中文说明]
1. 系统要求：macOS 12.0 (Monterey) 及以上版本，Apple Silicon (M1/M2/M3/M4) 芯片。
2. 安装方法：将 XEHN.app 拖入「应用程序 (/Applications)」文件夹。
3. 首次打开若遇到 Gatekeeper“无法验证开发者/已损坏”提示（未购买 Apple Developer 公证签名导致）：
   请在终端运行以下命令移除隔离属性：
     xattr -dr com.apple.quarantine /Applications/XEHN.app
4. 权限说明：
   - 系统代理模式可直接使用；若系统安全策略拦截 networksetup，将弹出 macOS 管理员授权提示。
   - 开启「系统网卡 (TUN)」全局接管模式需要 root/管理员权限。
5. 可选赛风 (Psiphon) 出站：
   如需使用 Psiphon 二次出站，请将 macOS arm64 版 psiphon 可执行文件与 client.config / psiphon.config 放入：
     XEHN.app/Contents/Resources/core/
   （或 ~/Library/Application Support/xehn/core/）。
6. 数据目录：~/Library/Application Support/xehn/

[English Guide]
1. Requirements: macOS 12.0+ on Apple Silicon (arm64).
2. Install: Drag XEHN.app into /Applications.
3. First Launch (Gatekeeper): Because this release uses Go ad-hoc Mach-O code signing rather than a paid Apple notarized certificate, if macOS warns about an unidentified developer, run in Terminal:
     xattr -dr com.apple.quarantine /Applications/XEHN.app
4. Permissions:
   - System Proxy mode uses macOS networksetup (prompts for admin authorization only if needed).
   - System Tunnel (TUN) mode requires administrator/root privileges to create a utun interface.
5. Optional Psiphon Exit:
   Place macOS arm64 psiphon binary and client.config / psiphon.config in:
     XEHN.app/Contents/Resources/core/ (or ~/Library/Application Support/xehn/core/).
6. App Data: ~/Library/Application Support/xehn/
EOF

echo "[7/7] Packaging $ZIP_NAME and SHA256SUMS.txt ..."
(
  cd "$DIST_DIR"
  zip -r -y "$ZIP_NAME" "XEHN.app" "README-macOS.txt" >/dev/null
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$ZIP_NAME" "README-macOS.txt" > "$DIST_DIR/SHA256SUMS.txt"
  else
    shasum -a 256 "$ZIP_NAME" "README-macOS.txt" > "$DIST_DIR/SHA256SUMS.txt"
  fi
)

echo "Done:"
ls -lh "$DIST_DIR/$ZIP_NAME" "$DIST_DIR/SHA256SUMS.txt"
