package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

//go:embed assets/worldmap_topo.json.gz
var worldMapTopoGZ []byte

// ISO 3166-1 numeric -> ISO-A2 mapping (aligned with macOS worldmap.js).
var wmNumToA2 = map[string]string{
	"156": "CN", "392": "JP", "702": "SG", "840": "US", "826": "GB",
	"276": "DE", "250": "FR", "124": "CA", "036": "AU", "410": "KR",
	"158": "TW", "344": "HK", "528": "NL", "756": "CH", "752": "SE",
	"356": "IN", "643": "RU", "076": "BR", "710": "ZA", "704": "VN",
	"764": "TH", "458": "MY", "360": "ID", "608": "PH", "380": "IT",
	"724": "ES", "616": "PL", "792": "TR", "784": "AE", "484": "MX",
	"554": "NZ", "578": "NO", "246": "FI", "208": "DK", "040": "AT",
	"056": "BE", "372": "IE", "620": "PT", "203": "CZ", "642": "RO",
	"804": "UA", "032": "AR", "152": "CL", "170": "CO", "376": "IL",
	"682": "SA", "818": "EG", "566": "NG", "404": "KE", "586": "PK",
	"050": "BD", "144": "LK", "104": "MM", "116": "KH", "418": "LA",
	"300": "GR", "348": "HU", "100": "BG", "703": "SK", "191": "HR",
}

// Country/Region focal coordinates [lon, lat] (aligned with macOS worldmap.js).
var wmCoords = map[string][2]float64{
	"LOCAL": {121.47, 31.23},
	"CN":    {116.4, 39.9}, "HK": {114.17, 22.32}, "TW": {121.56, 25.03},
	"JP": {139.69, 35.68}, "KR": {126.98, 37.56}, "SG": {103.82, 1.35},
	"US": {-98.5, 39.8}, "CA": {-106.3, 56.1}, "GB": {-0.12, 51.51},
	"DE": {10.45, 51.16}, "FR": {2.35, 48.86}, "NL": {4.90, 52.37},
	"CH": {8.23, 46.82}, "SE": {18.07, 59.33}, "AU": {151.21, -33.87},
	"IN": {77.21, 28.61}, "RU": {37.62, 55.76}, "BR": {-46.63, -23.55},
	"ZA": {28.04, -26.20}, "VN": {105.85, 21.03}, "TH": {100.50, 13.76},
	"MY": {101.69, 3.14}, "ID": {106.85, -6.21}, "PH": {120.98, 14.60},
	"IT": {12.50, 41.90}, "ES": {-3.70, 40.42}, "PL": {21.01, 52.23},
	"TR": {28.98, 41.01}, "AE": {55.27, 25.20}, "MX": {-99.13, 19.43},
	"NZ": {174.76, -36.85}, "NO": {10.75, 59.91}, "FI": {24.94, 60.17},
	"DK": {12.57, 55.68}, "AT": {16.37, 48.21}, "BE": {4.35, 50.85},
	"IE": {-6.26, 53.35}, "PT": {-9.14, 38.72}, "CZ": {14.44, 50.08},
	"RO": {26.10, 44.43}, "UA": {30.52, 50.45}, "AR": {-58.38, -34.60},
}

func wmMercX(lon float64) float64 {
	return (lon + 180.0) / 360.0
}

func wmMercY(lat float64) float64 {
	if lat < -72 {
		lat = -72
	}
	if lat > 78 {
		lat = 78
	}
	rad := lat * math.Pi / 180.0
	return (1.0 - math.Log(math.Tan(rad)+1.0/math.Cos(rad))/math.Pi) / 2.0
}

type wmPt struct {
	x, y float32
}

type wmFeature struct {
	a2    string
	rings [][]wmPt
}

type wmTopoJSON struct {
	Transform struct {
		Scale     [2]float64 `json:"scale"`
		Translate [2]float64 `json:"translate"`
	} `json:"transform"`
	Arcs    [][][2]int `json:"arcs"`
	Objects struct {
		Countries struct {
			Geometries []struct {
				Type string          `json:"type"`
				ID   json.RawMessage `json:"id"`
				Arcs json.RawMessage `json:"arcs"`
			} `json:"geometries"`
		} `json:"countries"`
	} `json:"objects"`
}

var (
	wmFeaturesOnce sync.Once
	wmFeaturesList []wmFeature
)

func getWorldMapFeatures() []wmFeature {
	wmFeaturesOnce.Do(func() {
		gr, err := gzip.NewReader(bytes.NewReader(worldMapTopoGZ))
		if err != nil {
			return
		}
		defer gr.Close()
		var topo wmTopoJSON
		if err := json.NewDecoder(gr).Decode(&topo); err != nil {
			return
		}
		sx, sy := topo.Transform.Scale[0], topo.Transform.Scale[1]
		tx, ty := topo.Transform.Translate[0], topo.Transform.Translate[1]
		if sx == 0 && sy == 0 {
			sx, sy = 1, 1
		}

		decodedArcs := make([][]wmPt, len(topo.Arcs))
		for i, arc := range topo.Arcs {
			var x, y int
			pts := make([]wmPt, len(arc))
			for j, delta := range arc {
				x += delta[0]
				y += delta[1]
				lon := float64(x)*sx + tx
				lat := float64(y)*sy + ty
				pts[j] = wmPt{x: float32(wmMercX(lon)), y: float32(wmMercY(lat))}
			}
			decodedArcs[i] = pts
		}

		stitchRing := func(indices []int) []wmPt {
			var pts []wmPt
			for i, idx := range indices {
				rev := idx < 0
				ai := idx
				if rev {
					ai = ^idx
				}
				if ai < 0 || ai >= len(decodedArcs) {
					continue
				}
				arc := decodedArcs[ai]
				if rev {
					end := 0
					if i > 0 {
						end = 1
					}
					for j := len(arc) - 1; j >= end; j-- {
						pts = append(pts, arc[j])
					}
				} else {
					start := 0
					if i > 0 {
						start = 1
					}
					for j := start; j < len(arc); j++ {
						pts = append(pts, arc[j])
					}
				}
			}
			return pts
		}

		feats := make([]wmFeature, 0, len(topo.Objects.Countries.Geometries))
		for _, g := range topo.Objects.Countries.Geometries {
			idStr := strings.Trim(strings.TrimSpace(string(g.ID)), `"`)
			a2 := wmNumToA2[idStr]
			var rings [][]wmPt
			switch g.Type {
			case "Polygon":
				var poly [][]int
				if json.Unmarshal(g.Arcs, &poly) == nil {
					for _, r := range poly {
						if pts := stitchRing(r); len(pts) >= 3 {
							rings = append(rings, pts)
						}
					}
				}
			case "MultiPolygon":
				var mpoly [][][]int
				if json.Unmarshal(g.Arcs, &mpoly) == nil {
					for _, poly := range mpoly {
						for _, r := range poly {
							if pts := stitchRing(r); len(pts) >= 3 {
								rings = append(rings, pts)
							}
						}
					}
				}
			}
			if len(rings) > 0 {
				feats = append(feats, wmFeature{a2: a2, rings: rings})
			}
		}
		wmFeaturesList = feats
	})
	return wmFeaturesList
}

type wmCam struct {
	cx, cy, zoom float64
}

type wmState struct {
	cam       wmCam
	targetCam wmCam
	inited    bool
	phase     string // "disconnected", "connecting", "connected", "error"
	exitCC    string
	lastStep  float64 // unix seconds
	animT     float64
}

func wmDefaultCam() wmCam {
	return wmCam{cx: wmMercX(110), cy: wmMercY(28), zoom: 2.35}
}

func (s *wmState) setTarget(phase, exitCC string) {
	if !s.inited {
		s.cam = wmDefaultCam()
		s.targetCam = wmDefaultCam()
		s.inited = true
	}
	phase = strings.ToLower(strings.TrimSpace(phase))
	if phase == "" {
		phase = "disconnected"
	}
	exitCC = strings.ToUpper(strings.TrimSpace(exitCC))
	s.phase = phase
	s.exitCC = exitCC

	orig := wmCoords["LOCAL"]
	dest, hasDest := wmCoords[exitCC]
	if phase == "connected" && hasDest && exitCC != "CN" {
		ox, oy := wmMercX(orig[0]), wmMercY(orig[1])
		dx, dy := wmMercX(dest[0]), wmMercY(dest[1])
		spanX := math.Abs(dx - ox)
		spanY := math.Abs(dy - oy)
		span := math.Max(spanX*1.45, math.Max(spanY*2.15, 0.12))
		zoom := 0.50 / span
		if zoom < 1.12 {
			zoom = 1.12
		}
		if zoom > 2.75 {
			zoom = 2.75
		}
		s.targetCam = wmCam{
			cx:   (ox + dx) / 2.0,
			cy:   (oy+dy)/2.0 - 0.012,
			zoom: zoom,
		}
	} else {
		s.targetCam = wmDefaultCam()
	}
}

func (s *wmState) camSettled() bool {
	if !s.inited {
		return true
	}
	return math.Abs(s.targetCam.cx-s.cam.cx) < 0.0008 &&
		math.Abs(s.targetCam.cy-s.cam.cy) < 0.0008 &&
		math.Abs(s.targetCam.zoom-s.cam.zoom) < 0.002
}

func (s *wmState) step(nowSec float64) {
	if !s.inited {
		s.cam = wmDefaultCam()
		s.targetCam = wmDefaultCam()
		s.inited = true
	}
	dt := 0.033
	if s.lastStep > 0 {
		dt = nowSec - s.lastStep
		if dt < 0 {
			dt = 0
		}
		if dt > 0.08 {
			dt = 0.08
		}
	}
	s.lastStep = nowSec
	s.animT += dt

	if !s.camSettled() {
		k := 1.0 - math.Exp(-dt*5.5)
		s.cam.cx += (s.targetCam.cx - s.cam.cx) * k
		s.cam.cy += (s.targetCam.cy - s.cam.cy) * k
		s.cam.zoom += (s.targetCam.zoom - s.cam.zoom) * k
		if s.camSettled() {
			s.cam = s.targetCam
		}
	}
}

func (s *wmState) landKey(w, h int, dark bool) string {
	d := 0
	if dark {
		d = 1
	}
	return fmt.Sprintf("%dx%d|%d|%s|%s|%.4f,%.4f,%.3f",
		w, h, d, s.phase, s.exitCC, s.cam.cx, s.cam.cy, s.cam.zoom)
}

func wmProjectMerc(cam wmCam, w, h int, mx, my float64) (float64, float64) {
	fw, fh := float64(w), float64(h)
	scale := math.Min(fw, fh*1.85) * cam.zoom
	return (mx-cam.cx)*scale + fw*0.50, (my-cam.cy)*scale + fh*0.54
}

func wmProjectLonLat(cam wmCam, w, h int, lon, lat float64) (float64, float64) {
	return wmProjectMerc(cam, w, h, wmMercX(lon), wmMercY(lat))
}

// ---------------------------------------------------------------------------
// Premultiplied-BGRA software rasterizer (zero external deps, ultra-low RAM)
// ---------------------------------------------------------------------------

type wmRGBA struct {
	r, g, b, a float64
}

func wmBlendPx(pix []byte, w, h, x, y int, c wmRGBA, cov float64) {
	if x < 0 || y < 0 || x >= w || y >= h || cov <= 0 {
		return
	}
	a := c.a * cov
	if a <= 0.001 {
		return
	}
	if a > 1 {
		a = 1
	}
	idx := (y*w + x) * 4
	db := float64(pix[idx])
	dg := float64(pix[idx+1])
	dr := float64(pix[idx+2])
	da := float64(pix[idx+3]) / 255.0

	inv := 1.0 - a
	ob := c.b*a + db*inv
	og := c.g*a + dg*inv
	or := c.r*a + dr*inv
	oa := a + da*inv

	if ob > 255 {
		ob = 255
	}
	if og > 255 {
		og = 255
	}
	if or > 255 {
		or = 255
	}
	if oa > 1 {
		oa = 1
	}
	pix[idx] = byte(ob + 0.5)
	pix[idx+1] = byte(og + 0.5)
	pix[idx+2] = byte(or + 0.5)
	pix[idx+3] = byte(oa*255.0 + 0.5)
}

// wmFillPolygon fills a projected ring using fast even-odd scanline rasterization,
// skipping antimeridian-wrapping edges.
func wmFillPolygon(pix []byte, w, h int, pts [][2]float64, col wmRGBA, xsBuf []float64) []float64 {
	n := len(pts)
	if n < 3 {
		return xsBuf
	}
	minY, maxY := float64(h), -1.0
	for i := 0; i < n; i++ {
		if pts[i][1] < minY {
			minY = pts[i][1]
		}
		if pts[i][1] > maxY {
			maxY = pts[i][1]
		}
	}
	y0 := int(math.Floor(minY))
	y1 := int(math.Ceil(maxY))
	if y0 < 0 {
		y0 = 0
	}
	if y1 >= h {
		y1 = h - 1
	}
	jumpLimit := float64(w) * 0.45

	for y := y0; y <= y1; y++ {
		sy := float64(y) + 0.5
		xs := xsBuf[:0]
		j := n - 1
		for i := 0; i < n; i++ {
			x1, y1p := pts[j][0], pts[j][1]
			x2, y2p := pts[i][0], pts[i][1]
			j = i
			if math.Abs(x2-x1) > jumpLimit {
				continue
			}
			if (y1p <= sy && y2p > sy) || (y2p <= sy && y1p > sy) {
				t := (sy - y1p) / (y2p - y1p)
				xs = append(xs, x1+t*(x2-x1))
			}
		}
		xsBuf = xs
		if len(xs) < 2 {
			continue
		}
		sort.Float64s(xs)
		for k := 0; k+1 < len(xs); k += 2 {
			lx := int(math.Floor(xs[k]))
			rx := int(math.Ceil(xs[k+1]))
			if lx < 0 {
				lx = 0
			}
			if rx >= w {
				rx = w - 1
			}
			for x := lx; x <= rx; x++ {
				fx := float64(x) + 0.5
				cov := 1.0
				if fx < xs[k]+0.5 {
					cov = math.Max(0, math.Min(1, fx-xs[k]+0.5))
				} else if fx > xs[k+1]-0.5 {
					cov = math.Max(0, math.Min(1, xs[k+1]-fx+0.5))
				}
				if cov > 0 {
					wmBlendPx(pix, w, h, x, y, col, cov)
				}
			}
		}
	}
	return xsBuf
}

// wmStrokeSegment draws an anti-aliased line segment with given thickness.
func wmStrokeSegment(pix []byte, w, h int, x0, y0, x1, y1, width float64, col wmRGBA) {
	if (x0 < -width && x1 < -width) || (x0 > float64(w)+width && x1 > float64(w)+width) ||
		(y0 < -width && y1 < -width) || (y0 > float64(h)+width && y1 > float64(h)+width) {
		return
	}
	halfW := width * 0.5
	pad := halfW + 1.2
	minX := int(math.Floor(math.Min(x0, x1) - pad))
	maxX := int(math.Ceil(math.Max(x0, x1) + pad))
	minY := int(math.Floor(math.Min(y0, y1) - pad))
	maxY := int(math.Ceil(math.Max(y0, y1) + pad))
	if minX < 0 {
		minX = 0
	}
	if maxX >= w {
		maxX = w - 1
	}
	if minY < 0 {
		minY = 0
	}
	if maxY >= h {
		maxY = h - 1
	}
	bax, bay := x1-x0, y1-y0
	den := bax*bax + bay*bay
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			pax, pay := px-x0, py-y0
			hh := 0.0
			if den > 1e-9 {
				hh = (pax*bax + pay*bay) / den
				if hh < 0 {
					hh = 0
				} else if hh > 1 {
					hh = 1
				}
			}
			dx := pax - bax*hh
			dy := pay - bay*hh
			d := math.Sqrt(dx*dx+dy*dy) - halfW
			cov := 0.5 - d/1.15
			if cov > 0 {
				if cov > 1 {
					cov = 1
				}
				wmBlendPx(pix, w, h, x, y, col, cov)
			}
		}
	}
}

func wmFillCircle(pix []byte, w, h int, cx, cy, rad float64, col wmRGBA) {
	pad := rad + 1.5
	minX, maxX := int(math.Floor(cx-pad)), int(math.Ceil(cx+pad))
	minY, maxY := int(math.Floor(cy-pad)), int(math.Ceil(cy+pad))
	if minX < 0 {
		minX = 0
	}
	if maxX >= w {
		maxX = w - 1
	}
	if minY < 0 {
		minY = 0
	}
	if maxY >= h {
		maxY = h - 1
	}
	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Sqrt(dx*dx+dy*dy) - rad
			cov := 0.5 - d/1.15
			if cov > 0 {
				if cov > 1 {
					cov = 1
				}
				wmBlendPx(pix, w, h, x, y, col, cov)
			}
		}
	}
}

func wmStrokeCircle(pix []byte, w, h int, cx, cy, rad, width float64, col wmRGBA) {
	halfW := width * 0.5
	pad := rad + halfW + 1.5
	minX, maxX := int(math.Floor(cx-pad)), int(math.Ceil(cx+pad))
	minY, maxY := int(math.Floor(cy-pad)), int(math.Ceil(cy+pad))
	if minX < 0 {
		minX = 0
	}
	if maxX >= w {
		maxX = w - 1
	}
	if minY < 0 {
		minY = 0
	}
	if maxY >= h {
		maxY = h - 1
	}
	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Abs(math.Sqrt(dx*dx+dy*dy)-rad) - halfW
			cov := 0.5 - d/1.15
			if cov > 0 {
				if cov > 1 {
					cov = 1
				}
				wmBlendPx(pix, w, h, x, y, col, cov)
			}
		}
	}
}

func wmRadialGlow(pix []byte, w, h int, cx, cy, rad float64, col wmRGBA) {
	minX, maxX := int(math.Floor(cx-rad)), int(math.Ceil(cx+rad))
	minY, maxY := int(math.Floor(cy-rad)), int(math.Ceil(cy+rad))
	if minX < 0 {
		minX = 0
	}
	if maxX >= w {
		maxX = w - 1
	}
	if minY < 0 {
		minY = 0
	}
	if maxY >= h {
		maxY = h - 1
	}
	invR := 1.0 / math.Max(1, rad)
	for y := minY; y <= maxY; y++ {
		dy := (float64(y) + 0.5 - cy) * invR
		dy2 := dy * dy
		for x := minX; x <= maxX; x++ {
			dx := (float64(x) + 0.5 - cx) * invR
			d2 := dx*dx + dy2
			if d2 >= 1 {
				continue
			}
			f := 1.0 - math.Sqrt(d2)
			wmBlendPx(pix, w, h, x, y, col, f*f)
		}
	}
}

// wmClipRoundedRect multiplies pixel alpha by a smooth anti-aliased rounded
// rectangle SDF so the map fits flush inside the Hero Card corners.
func wmClipRoundedRect(pix []byte, w, h int, radius float64) {
	if radius <= 0 {
		return
	}
	hw := float64(w) * 0.5
	hh := float64(h) * 0.5
	r := math.Min(radius, math.Min(hw, hh))
	bx := hw - r
	by := hh - r
	rInt := int(math.Ceil(r)) + 2

	for y := 0; y < h; y++ {
		if y >= rInt && y < h-rInt {
			continue
		}
		py := math.Abs(float64(y)+0.5-hh) - by
		for x := 0; x < w; x++ {
			if x >= rInt && x < w-rInt {
				continue
			}
			px := math.Abs(float64(x)+0.5-hw) - bx
			qx := math.Max(px, 0)
			qy := math.Max(py, 0)
			sd := math.Sqrt(qx*qx+qy*qy) + math.Min(math.Max(px, py), 0) - r
			cov := 0.5 - sd/1.15
			if cov >= 1 {
				continue
			}
			idx := (y*w + x) * 4
			if cov <= 0 {
				pix[idx] = 0
				pix[idx+1] = 0
				pix[idx+2] = 0
				pix[idx+3] = 0
				continue
			}
			pix[idx] = byte(float64(pix[idx])*cov + 0.5)
			pix[idx+1] = byte(float64(pix[idx+1])*cov + 0.5)
			pix[idx+2] = byte(float64(pix[idx+2])*cov + 0.5)
			pix[idx+3] = byte(float64(pix[idx+3])*cov + 0.5)
		}
	}
}

// renderWorldMapStatic paints the cached cartographic world map background
// (atmospheric radial aura, latitude graticules, Natural Earth countries,
// CN origin highlight, emerald exit country highlight) into premultiplied BGRA.
func renderWorldMapStatic(pix []byte, w, h int, s *wmState, dark bool, cornerRadius float64) {
	clear(pix)
	if w < 16 || h < 16 {
		return
	}
	connected := s.phase == "connected"
	connecting := s.phase == "connecting"
	fault := s.phase == "error"

	// 1. Subtle atmospheric radial aura (VORA Obsidian Slate + Calm Emerald).
	var aura wmRGBA
	if dark {
		switch {
		case connected:
			aura = wmRGBA{16, 185, 129, 0.14}
		case fault:
			aura = wmRGBA{239, 68, 68, 0.14}
		case connecting:
			aura = wmRGBA{59, 130, 246, 0.15}
		default:
			aura = wmRGBA{59, 130, 246, 0.08}
		}
	} else {
		switch {
		case connected:
			aura = wmRGBA{16, 185, 129, 0.11}
		case fault:
			aura = wmRGBA{220, 38, 38, 0.10}
		default:
			aura = wmRGBA{59, 130, 246, 0.08}
		}
	}
	maxDim := math.Max(float64(w), float64(h))
	wmRadialGlow(pix, w, h, float64(w)*0.50, float64(h)*0.46, maxDim*0.72, aura)

	// 2. Subtle latitude graticule lines (-40..+60 every 20 deg).
	gridCol := wmRGBA{15, 23, 42, 0.045}
	if dark {
		gridCol = wmRGBA{255, 255, 255, 0.035}
	}
	for lat := -40.0; lat <= 60.0; lat += 20.0 {
		_, gy := wmProjectLonLat(s.cam, w, h, 0, lat)
		iy := int(math.Round(gy))
		if iy >= 0 && iy < h {
			for x := 0; x < w; x++ {
				wmBlendPx(pix, w, h, x, iy, gridCol, 1.0)
			}
		}
	}

	// 3. Natural Earth country polygons + crisp VORA borders.
	baseFill := wmRGBA{113, 113, 122, 0.16}
	baseStroke := wmRGBA{113, 113, 122, 0.36}
	if dark {
		baseFill = wmRGBA{255, 255, 255, 0.075}
		baseStroke = wmRGBA{255, 255, 255, 0.15}
	}

	feats := getWorldMapFeatures()
	var originFeat, exitFeat *wmFeature
	projBuf := make([][2]float64, 0, 128)
	xsBuf := make([]float64, 0, 32)
	jumpLimit := float64(w) * 0.45

	drawFeat := func(f *wmFeature, fill, stroke wmRGBA, strokeW float64) {
		for _, ring := range f.rings {
			projBuf = projBuf[:0]
			for _, pt := range ring {
				px, py := wmProjectMerc(s.cam, w, h, float64(pt.x), float64(pt.y))
				projBuf = append(projBuf, [2]float64{px, py})
			}
			xsBuf = wmFillPolygon(pix, w, h, projBuf, fill, xsBuf)
			n := len(projBuf)
			for i := 0; i < n; i++ {
				a := projBuf[i]
				b := projBuf[(i+1)%n]
				if math.Abs(b[0]-a[0]) > jumpLimit {
					continue
				}
				wmStrokeSegment(pix, w, h, a[0], a[1], b[0], b[1], strokeW, stroke)
			}
		}
	}

	for i := range feats {
		f := &feats[i]
		if f.a2 == "CN" {
			originFeat = f
			continue
		}
		if connected && s.exitCC != "" && f.a2 == s.exitCC {
			exitFeat = f
			continue
		}
		drawFeat(f, baseFill, baseStroke, 0.85)
	}

	// Origin country highlight (CN — VORA calm blue).
	if originFeat != nil {
		var oFill, oStroke wmRGBA
		switch {
		case connecting:
			if dark {
				oFill, oStroke = wmRGBA{16, 185, 129, 0.22}, wmRGBA{52, 211, 153, 0.72}
			} else {
				oFill, oStroke = wmRGBA{16, 185, 129, 0.18}, wmRGBA{16, 185, 129, 0.65}
			}
		case connected:
			if dark {
				oFill, oStroke = wmRGBA{59, 130, 246, 0.16}, wmRGBA{96, 165, 250, 0.44}
			} else {
				oFill, oStroke = wmRGBA{59, 130, 246, 0.14}, wmRGBA{59, 130, 246, 0.40}
			}
		default:
			if dark {
				oFill, oStroke = wmRGBA{59, 130, 246, 0.22}, wmRGBA{96, 165, 250, 0.66}
			} else {
				oFill, oStroke = wmRGBA{59, 130, 246, 0.20}, wmRGBA{59, 130, 246, 0.58}
			}
		}
		drawFeat(originFeat, oFill, oStroke, 1.15)
	}

	// Exit country highlight (illuminated in VORA calm emerald!).
	if exitFeat != nil {
		var eFill, eStroke wmRGBA
		if dark {
			eFill, eStroke = wmRGBA{16, 185, 129, 0.32}, wmRGBA{52, 211, 153, 0.90}
		} else {
			eFill, eStroke = wmRGBA{16, 185, 129, 0.26}, wmRGBA{5, 150, 105, 0.84}
		}
		drawFeat(exitFeat, eFill, eStroke, 1.35)
	}

	wmClipRoundedRect(pix, w, h, cornerRadius)
}

func wmDrawPin(pix []byte, w, h int, x, y, animT float64, fill, glow wmRGBA, pulse bool, rings int, scale float64) {
	if pulse && rings > 0 {
		for i := 0; i < rings; i++ {
			phase := math.Mod(animT*0.85+float64(i)/float64(rings), 1.0)
			r := (6.0 + phase*24.0) * scale
			c := glow
			c.a = (1.0 - phase) * 0.48
			wmStrokeCircle(pix, w, h, x, y, r, 2.0*scale, c)
		}
	}
	gc := glow
	gc.a = 0.45
	wmRadialGlow(pix, w, h, x, y, 13.0*scale, gc)
	wmFillCircle(pix, w, h, x, y, 5.2*scale, fill)
	wmStrokeCircle(pix, w, h, x, y, 5.2*scale, 2.0*scale, wmRGBA{255, 255, 255, 0.95})
}

// renderWorldMapOverlay paints the dynamic connection elements on top of the
// cached static map: curved Bezier flight arc, traveler dot, and radar pins.
func renderWorldMapOverlay(pix []byte, w, h int, s *wmState, dark bool, scale float64) {
	clear(pix)
	if w < 16 || h < 16 {
		return
	}
	connected := s.phase == "connected"
	connecting := s.phase == "connecting"
	fault := s.phase == "error"

	orig := wmCoords["LOCAL"]
	ox, oy := wmProjectLonLat(s.cam, w, h, orig[0], orig[1])
	dest, hasDest := wmCoords[s.exitCC]

	if connected && hasDest && s.exitCC != "CN" {
		dx, dy := wmProjectLonLat(s.cam, w, h, dest[0], dest[1])
		mx := (ox + dx) * 0.5
		lift := math.Min(92.0*scale, math.Hypot(dx-ox, dy-oy)*0.28)
		my := (oy+dy)*0.5 - lift

		// 1. VORA blue-to-emerald two-hop trajectory arc.
		const steps = 36
		glowCol := wmRGBA{16, 185, 129, 0.22}
		dashCol := wmRGBA{5, 150, 105, 0.92}
		if dark {
			dashCol = wmRGBA{52, 211, 153, 0.94}
		}
		var prevX, prevY float64
		for i := 0; i <= steps; i++ {
			u := float64(i) / float64(steps)
			inv := 1.0 - u
			bx := inv*inv*ox + 2*inv*u*mx + u*u*dx
			by := inv*inv*oy + 2*inv*u*my + u*u*dy
			if i > 0 {
				segCol := dashCol
				if u < 0.45 {
					segCol = wmRGBA{59, 130, 246, 0.92}
				}
				wmStrokeSegment(pix, w, h, prevX, prevY, bx, by, 4.4*scale, glowCol)
				// Dashed first-hop feel transitioning to crisp solid second-hop feel.
				if u >= 0.45 || i%2 == 1 {
					wmStrokeSegment(pix, w, h, prevX, prevY, bx, by, 2.0*scale, segCol)
				}
			}
			prevX, prevY = bx, by
		}

		// 2. Luminous traveler dot (settles calmly at u=0.58 once camera stops).
		u := 0.58
		if !s.camSettled() {
			u = math.Mod(s.animT*0.55, 1.0)
		}
		inv := 1.0 - u
		tx := inv*inv*ox + 2*inv*u*mx + u*u*dx
		ty := inv*inv*oy + 2*inv*u*my + u*u*dy
		wmRadialGlow(pix, w, h, tx, ty, 11.0*scale, wmRGBA{16, 185, 129, 0.52})
		wmFillCircle(pix, w, h, tx, ty, 3.8*scale, wmRGBA{110, 231, 183, 1.0})

		// 3. Exit emerald pin + Origin blue pin.
		exitGlow := wmRGBA{5, 150, 105, 1.0}
		if dark {
			exitGlow = wmRGBA{52, 211, 153, 1.0}
		}
		wmDrawPin(pix, w, h, dx, dy, s.animT, wmRGBA{16, 185, 129, 1.0}, exitGlow, !s.camSettled(), 1, scale)
		wmDrawPin(pix, w, h, ox, oy, s.animT, wmRGBA{59, 130, 246, 1.0}, wmRGBA{96, 165, 250, 1.0}, false, 0, scale)
	} else {
		pinCol := wmRGBA{59, 130, 246, 1.0}
		ringCol := wmRGBA{96, 165, 250, 1.0}
		rings := 0
		if fault {
			pinCol, ringCol = wmRGBA{239, 68, 68, 1.0}, wmRGBA{248, 113, 113, 1.0}
		} else if connecting {
			pinCol, ringCol = wmRGBA{16, 185, 129, 1.0}, wmRGBA{52, 211, 153, 1.0}
			rings = 2
		}
		wmDrawPin(pix, w, h, ox, oy, s.animT, pinCol, ringCol, connecting, rings, scale)
	}
}
