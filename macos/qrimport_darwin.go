//go:build darwin

package main

import (
	"bytes"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func setClipboardText(text string) error {
	cmd := exec.Command("/usr/bin/pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func ReadClipboardText() (string, error) {
	out, err := exec.Command("/usr/bin/pbpaste").Output()
	if err != nil {
		return "", fmt.Errorf("读取剪贴板失败: %w", err)
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "", fmt.Errorf("剪贴板文本为空")
	}
	return s, nil
}

func ReadClipboardImage() (image.Image, error) {
	tmpDir, err := os.MkdirTemp("", "xehn-clip-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	outPath := filepath.Join(tmpDir, "clip.png")
	script := fmt.Sprintf(`set imgData to the clipboard as «class PNGf»
set fp to open for access POSIX file %q with write permission
write imgData to fp
close access fp`, outPath)
	if out, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("剪贴板中没有可用图片: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("解码剪贴板图片失败: %w", err)
	}
	return img, nil
}

func ImportFromClipboard() (string, string, error) {
	text, terr := ReadClipboardText()
	if terr == nil && text != "" {
		// If clipboard text is plain text and not a random file path when an image exists, use it;
		// however on macOS copying an image file sometimes puts the filename in pbpaste.
		if _, statErr := os.Stat(text); statErr == nil && isQRImage(text) {
			if code, qerr := DecodeQRFile(text); qerr == nil {
				return code, "qr", nil
			}
		}
		return text, "text", nil
	}
	img, ierr := ReadClipboardImage()
	if ierr != nil {
		return "", "", fmt.Errorf("从剪贴板导入失败（文本：%v；图片：%v）", terr, ierr)
	}
	code, qerr := DecodeQRImage(img)
	if qerr != nil {
		return "", "", fmt.Errorf("从剪贴板导入失败（文本：%v；二维码：%v）", terr, qerr)
	}
	return code, "qr", nil
}
