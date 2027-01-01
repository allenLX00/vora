//go:build !windows

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func isQRImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp":
		return true
	}
	return false
}

const (
	dibRGB       = 0
	dibBitfields = 3
)

func DecodeQRImage(img image.Image) (string, error) {
	if img == nil {
		return "", fmt.Errorf("二维码图像为空")
	}
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return "", fmt.Errorf("二维码图像二值化失败: %w", err)
	}
	result, err := qrcode.NewQRCodeReader().Decode(bmp, nil)
	if err != nil {
		return "", fmt.Errorf("未能在图像中识别到二维码: %w", err)
	}
	return result.GetText(), nil
}

func DecodeQRBytes(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", fmt.Errorf("二维码图片数据为空")
	}
	if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
		return DecodeQRImage(img)
	}
	if len(raw) >= 14 && raw[0] == 'B' && raw[1] == 'M' {
		img, err := decodeBMPBytes(raw)
		if err != nil {
			return "", fmt.Errorf("解析 BMP 图片失败: %w", err)
		}
		return DecodeQRImage(img)
	}
	return "", fmt.Errorf("不支持的导入图片格式（仅支持 png/jpeg/gif/bmp）")
}

func DecodeQRFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取导入文件 %q 失败: %w", path, err)
	}
	return DecodeQRBytes(raw)
}

func decodeBMPBytes(raw []byte) (image.Image, error) {
	offBits := int(binary.LittleEndian.Uint32(raw[10:14]))
	if offBits < 14 || offBits > len(raw) {
		return nil, fmt.Errorf("BMP bfOffBits=%d 越界", offBits)
	}
	return dibToNRGBA(raw[14:], offBits-14)
}

func dibToNRGBA(data []byte, forcedPixelOffset int) (image.Image, error) {
	if len(data) < 40 {
		return nil, fmt.Errorf("DIB 头过短（%d 字节，需要 >=40）", len(data))
	}
	u32 := func(o int) uint32 { return binary.LittleEndian.Uint32(data[o : o+4]) }
	i32 := func(o int) int32 { return int32(binary.LittleEndian.Uint32(data[o : o+4])) }
	u16 := func(o int) uint16 { return binary.LittleEndian.Uint16(data[o : o+2]) }

	headerSize := int(u32(0))
	width := int(i32(4))
	height := int(i32(8))
	planes := u16(12)
	bitCount := int(u16(14))
	compression := u32(16)
	clrUsed := u32(32)

	if headerSize < 40 {
		return nil, fmt.Errorf("不支持的 DIB 头 biSize=%d", headerSize)
	}
	if planes != 1 {
		return nil, fmt.Errorf("不支持的 DIB biPlanes=%d", planes)
	}
	if bitCount != 24 && bitCount != 32 {
		return nil, fmt.Errorf("仅支持 24/32 位 DIB，当前 biBitCount=%d", bitCount)
	}
	if compression != dibRGB && compression != dibBitfields {
		return nil, fmt.Errorf("不支持的 DIB 压缩方式 biCompression=%d", compression)
	}
	if width <= 0 || height == 0 {
		return nil, fmt.Errorf("非法的 DIB 尺寸 %dx%d", width, height)
	}
	topDown := false
	if height < 0 {
		topDown = true
		height = -height
	}
	pixelOffset := forcedPixelOffset
	if pixelOffset < 0 {
		pixelOffset = headerSize
		if compression == dibBitfields && headerSize == 40 {
			pixelOffset += 12
		}
		pixelOffset += int(clrUsed) * 4
	}
	stride := ((width*bitCount + 31) / 32) * 4
	if pixelOffset < 0 || pixelOffset+stride*height > len(data) {
		return nil, fmt.Errorf("DIB 像素数据不完整")
	}
	bpp := bitCount / 8
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for row := 0; row < height; row++ {
		y := row
		if !topDown {
			y = height - 1 - row
		}
		line := pixelOffset + row*stride
		for x := 0; x < width; x++ {
			p := line + x*bpp
			b, g, r := data[p], data[p+1], data[p+2]
			di := y*img.Stride + x*4
			img.Pix[di], img.Pix[di+1], img.Pix[di+2], img.Pix[di+3] = r, g, b, 0xff
		}
	}
	return img, nil
}
