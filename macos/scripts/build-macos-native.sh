#!/usr/bin/env bash
set -euo pipefail

if [ "$(uname -s)" != "Darwin" ]; then
  echo "ERROR: scripts/build-macos-native.sh must be run on macOS (Darwin) with Xcode/Swift installed." >&2
  exit 1
fi

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"
APP_DIR="$DIST_DIR/XEHN-Native.app"
CONTENTS_DIR="$APP_DIR/Contents"
MACOS_DIR="$CONTENTS_DIR/MacOS"
RES_DIR="$CONTENTS_DIR/Resources"
CORE_DIR="$RES_DIR/core"
LIC_DIR="$RES_DIR/licenses"
NATIVE_PKG="$ROOT_DIR/macos-native"

APP_VERSION="4.6.18"
MIHOMO_VERSION="v1.19.34"
ZIP_NAME="XEHN-Native-v${APP_VERSION}-macos-arm64.zip"
PSIPHON_ASSET=""
PSIPHON_CONFIG_ASSET=""
PSIPHON_CONFIG_SHA256=""
PSIPHON_CORE_REF="${PSIPHON_CORE_REF:-staging-client}"
XEHN_RELEASE_REPO="${XEHN_RELEASE_REPO:-hezhanleiok/xehn}"
BUILD_STAMP="$(date -u +%Y%m%d-%H%M)"

export GOTOOLCHAIN="${GOTOOLCHAIN:-local}"

echo "[1/9] Preparing native bundle directories under $APP_DIR ..."
rm -rf "$APP_DIR" "$DIST_DIR/$ZIP_NAME" "$DIST_DIR/README-macOS-Native.txt" "$DIST_DIR/SHA256SUMS-native.txt"
rm -f "$DIST_DIR"/psiphon-darwin-arm64-*.zip "$DIST_DIR"/psiphon-client-config-*.zip
mkdir -p "$MACOS_DIR" "$CORE_DIR" "$LIC_DIR"

echo "[2/9] Staging mihomo darwin-arm64 ($MIHOMO_VERSION)..."
PLANA_MIHOMO="$DIST_DIR/XEHN.app/Contents/Resources/core/mihomo"
if [ -x "$PLANA_MIHOMO" ]; then
  cp "$PLANA_MIHOMO" "$CORE_DIR/mihomo"
else
  MIHOMO_GZ="$DIST_DIR/mihomo-darwin-arm64.gz"
  curl -fL --retry 3 --connect-timeout 15 -o "$MIHOMO_GZ" \
    "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/mihomo-darwin-arm64-${MIHOMO_VERSION}.gz"
  gzip -dc "$MIHOMO_GZ" > "$CORE_DIR/mihomo"
  rm -f "$MIHOMO_GZ"
fi
chmod 0755 "$CORE_DIR/mihomo"

echo "[3/9] Building Psiphon ConsoleClient for darwin-arm64 from upstream ($PSIPHON_CORE_REF)..."
PSIPHON_SRC="$(mktemp -d "$DIST_DIR/psiphon-src.XXXXXX")"
cleanup_psiphon_src() { rm -rf "$PSIPHON_SRC"; }
trap cleanup_psiphon_src EXIT
git clone --quiet --depth 1 --branch "$PSIPHON_CORE_REF" \
  https://github.com/Psiphon-Labs/psiphon-tunnel-core.git "$PSIPHON_SRC"
(
  cd "$PSIPHON_SRC"
  env CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build \
    -trimpath -buildvcs=false -ldflags "-s -w" \
    -o "$CORE_DIR/psiphon" ./ConsoleClient
)
chmod 0755 "$CORE_DIR/psiphon"
rm -rf "$PSIPHON_SRC"
trap - EXIT
codesign --force --sign - "$CORE_DIR/psiphon"
if command -v shasum >/dev/null 2>&1; then
  PSIPHON_BINARY_SHA256="$(shasum -a 256 "$CORE_DIR/psiphon" | awk '{print $1}')"
else
  PSIPHON_BINARY_SHA256="$(sha256sum "$CORE_DIR/psiphon" | awk '{print $1}')"
fi
PSIPHON_BINARY_SHA256="$(printf '%s' "$PSIPHON_BINARY_SHA256" | tr '[:upper:]' '[:lower:]')"
PSIPHON_ASSET="$DIST_DIR/psiphon-darwin-arm64-${PSIPHON_BINARY_SHA256}.zip"

# Psiphon client.config contains the official sponsor/propagation identifiers and
# authenticated server-list sources. Prefer maintainer secret or local file; otherwise
# auto-stage the official client.config + server_list.dat from upstream XEHN release.
XEHN_UPSTREAM_ZIP_URL="${XEHN_UPSTREAM_ZIP_URL:-https://github.com/hezhanleiok/xehn/releases/download/v1.0.4/XEHN.1.0.4.zip}"
if [ -n "${PSIPHON_CONFIG:-}" ] && [ -s "$PSIPHON_CONFIG" ]; then
  cp "$PSIPHON_CONFIG" "$CORE_DIR/client.config"
  chmod 0600 "$CORE_DIR/client.config"
elif [ -s "$ROOT_DIR/core/client.config" ]; then
  cp "$ROOT_DIR/core/client.config" "$CORE_DIR/client.config"
  chmod 0600 "$CORE_DIR/client.config"
  if [ -s "$ROOT_DIR/core/server_list.dat" ]; then
    cp "$ROOT_DIR/core/server_list.dat" "$CORE_DIR/server_list.dat"
    chmod 0644 "$CORE_DIR/server_list.dat"
  fi
else
  echo "      Auto-staging official Psiphon client.config & server_list.dat from upstream XEHN release..."
  UPSTREAM_ZIP="$DIST_DIR/xehn-upstream-psiphon.zip"
  if curl -fL --retry 3 --connect-timeout 15 -o "$UPSTREAM_ZIP" "$XEHN_UPSTREAM_ZIP_URL"; then
    python3 - "$UPSTREAM_ZIP" "$CORE_DIR" <<'PYEOF'
import os, sys, zipfile
zip_path, core_dir = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(zip_path) as zf:
    for name in zf.namelist():
        norm = name.replace("\\", "/")
        base = norm.rsplit("/", 1)[-1]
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
  else
    echo "WARNING: failed to fetch upstream XEHN zip for Psiphon client.config" >&2
  fi
fi
if [ -s "$CORE_DIR/client.config" ]; then
  if command -v shasum >/dev/null 2>&1; then
    PSIPHON_CONFIG_SHA256="$(shasum -a 256 "$CORE_DIR/client.config" | awk '{print $1}')"
  else
    PSIPHON_CONFIG_SHA256="$(sha256sum "$CORE_DIR/client.config" | awk '{print $1}')"
  fi
  PSIPHON_CONFIG_SHA256="$(printf '%s' "$PSIPHON_CONFIG_SHA256" | tr '[:upper:]' '[:lower:]')"
  PSIPHON_CONFIG_ASSET="$DIST_DIR/psiphon-client-config-${PSIPHON_CONFIG_SHA256}.zip"
  if command -v shasum >/dev/null 2>&1; then
    (cd "$CORE_DIR" && shasum -a 256 client.config > SHA256SUMS && zip -q -j "$PSIPHON_CONFIG_ASSET" client.config SHA256SUMS)
  else
    (cd "$CORE_DIR" && sha256sum client.config > SHA256SUMS && zip -q -j "$PSIPHON_CONFIG_ASSET" client.config SHA256SUMS)
  fi
  rm -f "$CORE_DIR/SHA256SUMS"
fi

# The app bundle contains the sidecar; this standalone, checksummed asset is
# also uploaded to GitHub Releases so older installs can use the in-app repair.
if command -v shasum >/dev/null 2>&1; then
  (cd "$CORE_DIR" && shasum -a 256 psiphon > SHA256SUMS && zip -q -j "$PSIPHON_ASSET" psiphon SHA256SUMS)
else
  (cd "$CORE_DIR" && sha256sum psiphon > SHA256SUMS && zip -q -j "$PSIPHON_ASSET" psiphon SHA256SUMS)
fi
rm -f "$CORE_DIR/SHA256SUMS"

download_geo() {
  local name="$1"
  local min_bytes=524288
  local plana_geo="$DIST_DIR/XEHN.app/Contents/Resources/core/${name}"
  local dest="$CORE_DIR/$name"
  if [ -f "$plana_geo" ] && [ "$(wc -c < "$plana_geo")" -ge "$min_bytes" ]; then
    cp "$plana_geo" "$dest"
    chmod 0644 "$dest"
    return 0
  fi
  local urls=(
    "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/${name}"
    "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/${name}"
    "https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/${name}"
  )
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

echo "[4/9] Staging Geo databases..."
download_geo "geosite.dat"
download_geo "geoip.metadb"

echo "[5/9] Generating AppIcon.icns using sips and iconutil ..."
ICONSET_DIR="$DIST_DIR/XEHN-Native-AppIcon.iconset"
SRC_ICON="$ROOT_DIR/webui/assets/branding/xehn-appicon.png"
rm -rf "$ICONSET_DIR"
mkdir -p "$ICONSET_DIR"
for sz in 16 32 128 256 512; do
  sips -z "$sz" "$sz" "$SRC_ICON" --out "$ICONSET_DIR/icon_${sz}x${sz}.png" >/dev/null
  sz2=$((sz * 2))
  sips -z "$sz2" "$sz2" "$SRC_ICON" --out "$ICONSET_DIR/icon_${sz}x${sz}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET_DIR" -o "$RES_DIR/AppIcon.icns"
rm -rf "$ICONSET_DIR"
chmod 0644 "$RES_DIR/AppIcon.icns"
cp "$ROOT_DIR/webui/assets/branding/xehn-logo.png" "$RES_DIR/xehn-logo.png"
chmod 0644 "$RES_DIR/xehn-logo.png"

echo "[6/9] Compiling Go engine xehn-core (darwin/arm64)..."
(
  cd "$ROOT_DIR"
  env CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${APP_VERSION} -X main.buildStamp=${BUILD_STAMP} -X main.psiphonBinarySHA256=${PSIPHON_BINARY_SHA256} -X main.psiphonClientConfigSHA256=${PSIPHON_CONFIG_SHA256} -X main.psiphonReleaseRepo=${XEHN_RELEASE_REPO} -X github.com/xhwarp/warp-client/internal/core.BundledCoreVersion=${MIHOMO_VERSION}" \
    -o "$MACOS_DIR/xehn-core" .
)
chmod 0755 "$MACOS_DIR/xehn-core"

echo "[7/9] Compiling SwiftUI native shell (arm64 release)..."
swift build --package-path "$NATIVE_PKG" -c release --arch arm64
SWIFT_BIN_DIR="$(swift build --package-path "$NATIVE_PKG" --show-bin-path -c release --arch arm64)"
cp "$SWIFT_BIN_DIR/XEHNNative" "$MACOS_DIR/XEHN"
chmod 0755 "$MACOS_DIR/XEHN"

echo "[8/9] Writing Info.plist, licenses, and README-macOS-Native.txt ..."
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
	<string>io.xehn.client.native</string>
	<key>CFBundleExecutable</key>
	<string>XEHN</string>
	<key>CFBundleIconFile</key>
	<string>AppIcon</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleVersion</key>
	<string>${APP_VERSION}</string>
	<key>CFBundleShortVersionString</key>
	<string>${APP_VERSION}</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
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

cat > "$DIST_DIR/README-macOS-Native.txt" <<EOF
XEHN Native (SwiftUI Shell) for macOS Apple Silicon arm64 v${APP_VERSION}
=====================================================================

[中文说明]
1. 系统要求：macOS 13.0+（Apple Silicon arm64），完整适配 macOS 26/27 (Golden Gate) 原生窗口与 Liquid Glass 侧栏（旧版本自动回退至 NSVisualEffectView 侧栏毛玻璃）。
2. 安装方法：将 XEHN-Native.app 拖入「应用程序 (/Applications)」，可重命名为 XEHN.app。
3. 首次启动（未公证 ad-hoc 签名）：如提示“无法验证开发者”，在终端运行：
     xattr -dr com.apple.quarantine /Applications/XEHN-Native.app
4. 状态栏托盘：右上角菜单栏图标可查看当前连接状态、出口国家/IP、一键连接或断开。
5. 数据目录：~/Library/Application Support/xehn/

[English Guide]
1. Requirements: macOS 13.0+ on Apple Silicon (arm64). Uses native SwiftUI Liquid Glass (.glassEffect) when built against macOS 26/27 SDK and falls back to NSVisualEffectView (.sidebar) on macOS 13-15.
2. Install: Drag XEHN-Native.app to /Applications.
3. First Launch (ad-hoc signed): If Gatekeeper warns on first open, run:
     xattr -dr com.apple.quarantine /Applications/XEHN-Native.app
4. Menu Bar Extra: View live status, exit country/IP, and toggle connection from the macOS menu bar.
5. App Data: ~/Library/Application Support/xehn/
6. Psiphon: the macOS arm64 ConsoleClient sidecar is bundled. If the maintainer did not provide PSIPHON_CLIENT_CONFIG_B64, import your official client.config in Proxy > Psiphon.
EOF

echo "[9/9] Ad-hoc code signing and packaging $ZIP_NAME ..."
codesign --force --sign - "$CORE_DIR/mihomo"
codesign --force --sign - "$MACOS_DIR/xehn-core"
codesign --force --sign - "$MACOS_DIR/XEHN"
codesign --force --sign - "$APP_DIR"
codesign --verify --deep --strict "$APP_DIR"

(
  cd "$DIST_DIR"
  zip -r -y "$ZIP_NAME" "XEHN-Native.app" "README-macOS-Native.txt" >/dev/null
  ASSETS=("$ZIP_NAME" "README-macOS-Native.txt" "$(basename "$PSIPHON_ASSET")")
  if [ -n "$PSIPHON_CONFIG_ASSET" ]; then
    ASSETS+=("$(basename "$PSIPHON_CONFIG_ASSET")")
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${ASSETS[@]}" > "SHA256SUMS-native.txt"
  else
    shasum -a 256 "${ASSETS[@]}" > "SHA256SUMS-native.txt"
  fi
)

echo "Done:"
ls -lh "$DIST_DIR/$ZIP_NAME" "$PSIPHON_ASSET" "$DIST_DIR/SHA256SUMS-native.txt"
if [ -n "$PSIPHON_CONFIG_ASSET" ]; then ls -lh "$PSIPHON_CONFIG_ASSET"; fi
