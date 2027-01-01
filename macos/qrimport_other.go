//go:build !windows && !darwin

package main

import (
	"fmt"
	"image"
	"os/exec"
	"strings"
)

func setClipboardText(text string) error {
	for _, args := range [][]string{
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
	} {
		if path, err := exec.LookPath(args[0]); err == nil {
			cmd := exec.Command(path, args[1:]...)
			cmd.Stdin = strings.NewReader(text)
			return cmd.Run()
		}
	}
	return fmt.Errorf("clipboard utility unavailable")
}

func ReadClipboardText() (string, error) {
	for _, args := range [][]string{
		{"wl-paste", "--no-newline"},
		{"xclip", "-o", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--output"},
	} {
		if path, err := exec.LookPath(args[0]); err == nil {
			out, err := exec.Command(path, args[1:]...).Output()
			if err == nil {
				if s := strings.TrimSpace(string(out)); s != "" {
					return s, nil
				}
			}
		}
	}
	return "", fmt.Errorf("剪贴板文本不可用或为空")
}

func ReadClipboardImage() (image.Image, error) {
	return nil, fmt.Errorf("当前平台不支持读取剪贴板图片")
}

func ImportFromClipboard() (string, string, error) {
	text, err := ReadClipboardText()
	if err != nil {
		return "", "", err
	}
	return text, "text", nil
}
