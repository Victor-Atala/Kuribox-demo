package plates

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

const (
	xprRelPath       = `game\assets\Cache\Resource\English_common_resource.xpr`
	cachedXprRelPath = `game\hdd\Z\Frontend\English_common_resource.xpr`
	citiesRelPath    = `game\assets\Frontend\Cities.Ini`
	backupRelDir     = `PCApp\placa_original`
	xprBakName       = "English_common_resource.xpr.bak"
	citiesBakName    = "Cities.Ini.bak"
)

// PlateSpec defines one PGR2 city license plate slot inside English_common_resource.xpr and Cities.Ini.
type PlateSpec struct {
	ID           string `json:"id"`
	CityName     string `json:"cityName"`
	Note         string `json:"note"`
	TexIndex     int    `json:"texIndex"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	IniKey       string `json:"iniKey"`
	PlateX       int    `json:"plateX"`
	PlateY       int    `json:"plateY"`
	DefaultColor string `json:"defaultColor"`
}

// PlateView combines static PlateSpec metadata with live state read from disk.
type PlateView struct {
	PlateSpec
	CurrentColor string `json:"currentColor"`
	Customized   bool   `json:"customized"`
	HasBackup    bool   `json:"hasBackup"`
}

// Catalog lists every license plate stored in English_common_resource.xpr (indices 18..30).
var Catalog = []PlateSpec{
	{ID: "hongkong", CityName: "Hong Kong", Note: "Placa panorámica principal (la más grande y visible)", TexIndex: 20, Width: 128, Height: 64, IniKey: "LicenceHongKong", PlateX: 66, PlateY: 21, DefaultColor: "#000000"},
	{ID: "yokohama", CityName: "Yokohama", Note: "Placa alta japonesa", TexIndex: 18, Width: 128, Height: 64, IniKey: "LicenceYokohama", PlateX: 74, PlateY: 35, DefaultColor: "#006600"},
	{ID: "washington", CityName: "Washington D.C.", Note: "Placa alta EE. UU.", TexIndex: 23, Width: 128, Height: 64, IniKey: "LicenceWashington", PlateX: 66, PlateY: 21, DefaultColor: "#000000"},
	{ID: "chicago", CityName: "Chicago", Note: "Placa alta Illinois", TexIndex: 24, Width: 128, Height: 64, IniKey: "LicenceChicago", PlateX: 66, PlateY: 25, DefaultColor: "#000000"},
	{ID: "moscow", CityName: "Moscú", Note: "Placa rusa angosta", TexIndex: 19, Width: 128, Height: 32, IniKey: "LicenceMoscow", PlateX: 52, PlateY: 7, DefaultColor: "#000000"},
	{ID: "barcelona", CityName: "Barcelona", Note: "Placa europea angosta", TexIndex: 26, Width: 128, Height: 32, IniKey: "LicenceBarcelona", PlateX: 66, PlateY: 6, DefaultColor: "#000000"},
	{ID: "florence", CityName: "Florencia", Note: "Placa italiana angosta", TexIndex: 25, Width: 128, Height: 32, IniKey: "LicenceFlorence", PlateX: 64, PlateY: 6, DefaultColor: "#000000"},
	{ID: "edinburgh", CityName: "Edimburgo", Note: "Placa escocesa angosta", TexIndex: 28, Width: 128, Height: 32, IniKey: "LicenceEdinburgh", PlateX: 66, PlateY: 6, DefaultColor: "#000000"},
	{ID: "stockholm", CityName: "Estocolmo", Note: "Placa sueca angosta", TexIndex: 21, Width: 128, Height: 32, IniKey: "LicenceStockholm", PlateX: 66, PlateY: 7, DefaultColor: "#000000"},
	{ID: "nurburgring", CityName: "Nürburgring", Note: "Placa alemana angosta", TexIndex: 27, Width: 128, Height: 32, IniKey: "LicenceNurburgring", PlateX: 66, PlateY: 7, DefaultColor: "#000000"},
	{ID: "sydney", CityName: "Sídney (y DLC París/Long Beach)", Note: "Usada también por las ciudades DLC", TexIndex: 30, Width: 128, Height: 32, IniKey: "LicenceSydney", PlateX: 66, PlateY: 5, DefaultColor: "#000000"},
	{ID: "california", CityName: "California (ranura extra)", Note: "Textura alta extra dentro del XPR", TexIndex: 22, Width: 128, Height: 64, IniKey: "", PlateX: 66, PlateY: 21, DefaultColor: "#000000"},
	{ID: "paris", CityName: "Francia / F (ranura extra)", Note: "Textura europea amarilla extra del XPR", TexIndex: 29, Width: 128, Height: 32, IniKey: "", PlateX: 66, PlateY: 6, DefaultColor: "#000000"},
}

var plateColPattern = regexp.MustCompile(`(?i)PlateCol\s*=\s*0x[0-9a-f]{8}`)

// FindSpec looks up a plate definition by ID.
func FindSpec(id string) (PlateSpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range Catalog {
		if spec.ID == norm {
			return spec, true
		}
	}
	return PlateSpec{}, false
}

// GameFiles returns the live XPR, live Cities.Ini, backup XPR, and backup Cities.Ini paths.
func GameFiles(gameDir string) (xprPath, citiesPath, xprBak, citiesBak string) {
	xprPath = filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(xprRelPath, `\`, "/")))
	citiesPath = filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(citiesRelPath, `\`, "/")))
	bakDir := filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(backupRelDir, `\`, "/")))
	xprBak = filepath.Join(bakDir, xprBakName)
	citiesBak = filepath.Join(bakDir, citiesBakName)
	return
}

// EnsureBackup saves pristine backups of the XPR and Cities.Ini only if missing.
func EnsureBackup(gameDir string) error {
	xprPath, citiesPath, xprBak, citiesBak := GameFiles(gameDir)
	if err := os.MkdirAll(filepath.Dir(xprBak), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(xprBak); errors.Is(err, os.ErrNotExist) {
		raw, err := os.ReadFile(xprPath)
		if err != nil {
			return fmt.Errorf("no se encontró English_common_resource.xpr: %w", err)
		}
		if err := writeAtomic(xprBak, raw); err != nil {
			return err
		}
	}
	if _, err := os.Stat(citiesBak); errors.Is(err, os.ErrNotExist) {
		raw, err := os.ReadFile(citiesPath)
		if err != nil {
			return fmt.Errorf("no se encontró Cities.Ini: %w", err)
		}
		if err := writeAtomic(citiesBak, raw); err != nil {
			return err
		}
	}
	return nil
}

// InspectPlates lists all plates with their current text color and customized status vs backup.
func InspectPlates(gameDir string) ([]PlateView, error) {
	xprPath, citiesPath, xprBak, _ := GameFiles(gameDir)
	curXPR, err := os.ReadFile(xprPath)
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer %s: %w", xprPath, err)
	}
	curIniText, err := readUTF16LEFile(citiesPath)
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer %s: %w", citiesPath, err)
	}
	bakXPR, bakErr := os.ReadFile(xprBak)
	hasBackup := bakErr == nil

	out := make([]PlateView, 0, len(Catalog))
	for _, spec := range Catalog {
		view := PlateView{
			PlateSpec:    spec,
			CurrentColor: spec.DefaultColor,
			HasBackup:    hasBackup,
		}
		if spec.IniKey != "" {
			if col, ok := readCityPlateColor(curIniText, spec.IniKey); ok {
				view.CurrentColor = col
			}
		}
		if hasBackup {
			curSlice, errA := textureByteSlice(curXPR, spec)
			bakSlice, errB := textureByteSlice(bakXPR, spec)
			if errA == nil && errB == nil && !bytes.Equal(curSlice, bakSlice) {
				view.Customized = true
			}
		}
		out = append(out, view)
	}
	return out, nil
}

// DecodePlatePNG extracts the given plate texture from XPR (or backup) as PNG bytes.
func DecodePlatePNG(gameDir, plateID string, fromBackup, opaquePreview bool) ([]byte, error) {
	spec, ok := FindSpec(plateID)
	if !ok {
		return nil, fmt.Errorf("placa desconocida: %s", plateID)
	}
	xprPath, _, xprBak, _ := GameFiles(gameDir)
	target := xprPath
	if fromBackup {
		target = xprBak
	}
	xpr, err := os.ReadFile(target)
	if err != nil {
		return nil, err
	}
	texBytes, err := textureByteSlice(xpr, spec)
	if err != nil {
		return nil, err
	}
	img := decodeDXT5(texBytes, spec.Width, spec.Height, opaquePreview)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ApplyCustomPlate encodes an input image into the chosen plate slot and updates Cities.Ini text color.
func ApplyCustomPlate(gameDir, plateID string, imgData []byte, fitMode, bgHex, textHex string) error {
	spec, ok := FindSpec(plateID)
	if !ok {
		return fmt.Errorf("placa desconocida: %s", plateID)
	}
	srcImg, _, err := image.Decode(bytes.NewReader(imgData))
	if err != nil {
		return fmt.Errorf("formato de imagen no compatible (%w)", err)
	}
	if err := EnsureBackup(gameDir); err != nil {
		return err
	}

	xprPath, citiesPath, _, _ := GameFiles(gameDir)
	xpr, err := os.ReadFile(xprPath)
	if err != nil {
		return err
	}
	off, size, err := locateTexture(xpr, spec)
	if err != nil {
		return err
	}

	bg := parseHexRGB(bgHex, color.NRGBA{18, 20, 24, 255})
	prepared := resamplePlate(srcImg, spec.Width, spec.Height, fitMode, bg)
	encoded := encodeDXT5Image(prepared, spec.Width, spec.Height)
	if len(encoded) != size {
		return fmt.Errorf("tamaño codificado inesperado (%d vs %d)", len(encoded), size)
	}
	copy(xpr[off:off+size], encoded)
	if err := writeAtomic(xprPath, xpr); err != nil {
		return fmt.Errorf("no se pudo guardar la placa (cierra PGR2 si está abierto): %w", err)
	}
	if err := syncCachedXPRBytes(gameDir, xpr); err != nil {
		return fmt.Errorf("no se pudo actualizar la caché Z: de la placa (cierra PGR2 si está abierto): %w", err)
	}

	if spec.IniKey != "" && strings.TrimSpace(textHex) != "" {
		col := parseHexRGB(textHex, color.NRGBA{})
		iniText, err := readUTF16LEFile(citiesPath)
		if err != nil {
			return err
		}
		updated, err := setCityPlateColor(iniText, spec.IniKey, formatPlateColARGB(col))
		if err != nil {
			return err
		}
		if err := writeUTF16LEFile(citiesPath, updated); err != nil {
			return fmt.Errorf("no se pudo actualizar Cities.Ini (cierra PGR2 si está abierto): %w", err)
		}
	}
	return nil
}

// RestorePlate restores either a single plate ID or "all" plates from PCApp\placa_original\.
func RestorePlate(gameDir, plateID string) error {
	xprPath, citiesPath, xprBak, citiesBak := GameFiles(gameDir)
	bakXPR, err := os.ReadFile(xprBak)
	if err != nil {
		return fmt.Errorf("no existe copia original en %s: %w", xprBak, err)
	}
	bakIniText, err := readUTF16LEFile(citiesBak)
	if err != nil {
		return fmt.Errorf("no existe copia original en %s: %w", citiesBak, err)
	}

	if strings.EqualFold(strings.TrimSpace(plateID), "all") {
		if err := writeAtomic(xprPath, bakXPR); err != nil {
			return err
		}
		if err := syncCachedXPRBytes(gameDir, bakXPR); err != nil {
			return fmt.Errorf("no se pudo restaurar la caché Z: (cierra PGR2 si está abierto): %w", err)
		}
		return writeUTF16LEFile(citiesPath, bakIniText)
	}

	spec, ok := FindSpec(plateID)
	if !ok {
		return fmt.Errorf("placa desconocida: %s", plateID)
	}
	curXPR, err := os.ReadFile(xprPath)
	if err != nil {
		return err
	}
	off, size, err := locateTexture(curXPR, spec)
	if err != nil {
		return err
	}
	bakSlice, err := textureByteSlice(bakXPR, spec)
	if err != nil {
		return err
	}
	copy(curXPR[off:off+size], bakSlice)
	if err := writeAtomic(xprPath, curXPR); err != nil {
		return fmt.Errorf("no se pudo restaurar la placa (cierra PGR2 si está abierto): %w", err)
	}
	if err := syncCachedXPRBytes(gameDir, curXPR); err != nil {
		return fmt.Errorf("no se pudo restaurar la caché Z: (cierra PGR2 si está abierto): %w", err)
	}

	if spec.IniKey != "" {
		if origCol, ok := readCityPlateColor(bakIniText, spec.IniKey); ok {
			curIniText, err := readUTF16LEFile(citiesPath)
			if err != nil {
				return err
			}
			colRGB := parseHexRGB(origCol, color.NRGBA{})
			updated, err := setCityPlateColor(curIniText, spec.IniKey, formatPlateColARGB(colRGB))
			if err != nil {
				return err
			}
			if err := writeUTF16LEFile(citiesPath, updated); err != nil {
				return err
			}
		}
	}
	return nil
}

func locateTexture(xpr []byte, spec PlateSpec) (offset, byteSize int, err error) {
	if len(xpr) < 12 || string(xpr[:4]) != "XPR0" {
		return 0, 0, errors.New("archivo XPR inválido (no es XPR0)")
	}
	hdrSize := int(binary.LittleEndian.Uint32(xpr[8:12]))
	pos := 12 + spec.TexIndex*20
	if pos+20 > hdrSize || pos+20 > len(xpr) {
		return 0, 0, fmt.Errorf("índice de textura %d fuera de rango", spec.TexIndex)
	}
	dataOff := int(binary.LittleEndian.Uint32(xpr[pos+4 : pos+8]))
	fmtVal := binary.LittleEndian.Uint32(xpr[pos+12 : pos+16])
	w := 1 << ((fmtVal >> 20) & 0xf)
	h := 1 << ((fmtVal >> 24) & 0xf)
	if w != spec.Width || h != spec.Height {
		return 0, 0, fmt.Errorf("dimensión inesperada en tex[%d]: %dx%d (esperado %dx%d)", spec.TexIndex, w, h, spec.Width, spec.Height)
	}
	byteSize = (w / 4) * (h / 4) * 16
	offset = hdrSize + dataOff
	if offset+byteSize > len(xpr) {
		return 0, 0, errors.New("los datos DXT5 exceden el tamaño del XPR")
	}
	return offset, byteSize, nil
}

func textureByteSlice(xpr []byte, spec PlateSpec) ([]byte, error) {
	off, size, err := locateTexture(xpr, spec)
	if err != nil {
		return nil, err
	}
	return xpr[off : off+size], nil
}

func writeAtomic(path string, data []byte) error {
	_ = os.Chmod(path, 0o644)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// syncCachedXPRBytes keeps PGR2's Xbox Z: partition cache synced when it already exists on disk.
func syncCachedXPRBytes(gameDir string, raw []byte) error {
	cachedPath := filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(cachedXprRelPath, `\`, "/")))
	if existing, err := os.ReadFile(cachedPath); err == nil {
		if bytes.Equal(existing, raw) {
			return nil
		}
		return writeAtomic(cachedPath, raw)
	}
	if info, err := os.Stat(filepath.Dir(cachedPath)); err == nil && info.IsDir() {
		return writeAtomic(cachedPath, raw)
	}
	return nil
}

// SyncCachedPlateXPR mirrors game\assets\Cache\Resource\English_common_resource.xpr into
// game\hdd\Z\Frontend\English_common_resource.xpr whenever the Xbox Z: cache is present.
func SyncCachedPlateXPR(gameDir string) error {
	xprPath, _, _, _ := GameFiles(gameDir)
	raw, err := os.ReadFile(xprPath)
	if err != nil {
		return err
	}
	return syncCachedXPRBytes(gameDir, raw)
}

func readUTF16LEFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(raw) < 2 || raw[0] != 0xFF || raw[1] != 0xFE {
		return "", fmt.Errorf("%s no tiene BOM UTF-16LE", filepath.Base(path))
	}
	u16 := make([]uint16, (len(raw)-2)/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(raw[2+i*2:])
	}
	return string(utf16.Decode(u16)), nil
}

func writeUTF16LEFile(path, text string) error {
	enc := utf16.Encode([]rune(text))
	out := make([]byte, 2+len(enc)*2)
	out[0], out[1] = 0xFF, 0xFE
	for i, v := range enc {
		binary.LittleEndian.PutUint16(out[2+i*2:], v)
	}
	return writeAtomic(path, out)
}

func cityBlockBounds(iniText, licenceKey string) (start, end int, ok bool) {
	anchor := "LicencePlate = " + licenceKey
	idx := strings.Index(iniText, anchor)
	if idx < 0 {
		return 0, 0, false
	}
	rest := iniText[idx:]
	nextCity := strings.Index(rest[1:], "[CITY]")
	if nextCity < 0 {
		return idx, len(iniText), true
	}
	return idx, idx + 1 + nextCity, true
}

func readCityPlateColor(iniText, licenceKey string) (string, bool) {
	s, e, ok := cityBlockBounds(iniText, licenceKey)
	if !ok {
		return "", false
	}
	m := plateColPattern.FindString(iniText[s:e])
	if m == "" {
		return "", false
	}
	pos := strings.LastIndex(strings.ToLower(m), "0x")
	if pos < 0 || pos+10 > len(m) {
		return "", false
	}
	hexARGB := m[pos+2 : pos+10]
	return "#" + strings.ToUpper(hexARGB[2:]), true
}

func setCityPlateColor(iniText, licenceKey, argbValue string) (string, error) {
	s, e, ok := cityBlockBounds(iniText, licenceKey)
	if !ok {
		return "", fmt.Errorf("no se encontró %s en Cities.Ini", licenceKey)
	}
	block := iniText[s:e]
	if !plateColPattern.MatchString(block) {
		return "", fmt.Errorf("no se encontró PlateCol en el bloque de %s", licenceKey)
	}
	newBlock := plateColPattern.ReplaceAllString(block, "PlateCol = "+argbValue)
	return iniText[:s] + newBlock + iniText[e:], nil
}

func parseHexRGB(hex string, fallback color.NRGBA) color.NRGBA {
	h := strings.TrimSpace(strings.TrimPrefix(hex, "#"))
	if len(h) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return fallback
	}
	return color.NRGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: 255,
	}
}

func formatPlateColARGB(c color.NRGBA) string {
	return fmt.Sprintf("0xff%02X%02X%02X", c.R, c.G, c.B)
}

func lanczos3(x float64) float64 {
	if x == 0 {
		return 1
	}
	ax := math.Abs(x)
	if ax >= 3 {
		return 0
	}
	px := math.Pi * x
	return (math.Sin(px) / px) * (math.Sin(px/3) / (px / 3))
}

func resamplePlate(src image.Image, dstW, dstH int, fitMode string, bg color.NRGBA) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	}

	cropX, cropY, cropW, cropH := float64(sb.Min.X), float64(sb.Min.Y), float64(sw), float64(sh)
	renderX, renderY, renderW, renderH := 0, 0, dstW, dstH

	mode := strings.ToLower(strings.TrimSpace(fitMode))
	switch mode {
	case "contain":
		scale := math.Min(float64(dstW)/float64(sw), float64(dstH)/float64(sh))
		renderW = max(1, int(math.Round(float64(sw)*scale)))
		renderH = max(1, int(math.Round(float64(sh)*scale)))
		renderX = (dstW - renderW) / 2
		renderY = (dstH - renderH) / 2
	case "stretch":
		// Full source to full destination.
	default: // "cover"
		srcAspect := float64(sw) / float64(sh)
		dstAspect := float64(dstW) / float64(dstH)
		if srcAspect > dstAspect {
			cropW = float64(sh) * dstAspect
			cropX += (float64(sw) - cropW) / 2.0
		} else {
			cropH = float64(sw) / dstAspect
			cropY += (float64(sh) - cropH) / 2.0
		}
	}

	lin := make([][4]float64, sw*sh)
	opaqueSrc := true
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			c := color.NRGBAModel.Convert(src.At(sb.Min.X+x, sb.Min.Y+y)).(color.NRGBA)
			if c.A < 250 {
				opaqueSrc = false
			}
			lin[y*sw+x] = [4]float64{
				math.Pow(float64(c.R)/255.0, 2.2),
				math.Pow(float64(c.G)/255.0, 2.2),
				math.Pow(float64(c.B)/255.0, 2.2),
				float64(c.A) / 255.0,
			}
		}
	}

	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		for x := 0; x < dstW; x++ {
			out.SetNRGBA(x, y, color.NRGBA{bg.R, bg.G, bg.B, 248})
		}
	}

	srcStartX := cropX - float64(sb.Min.X)
	srcStartY := cropY - float64(sb.Min.Y)

	tmp := make([][4]float64, renderW*sh)
	scaleX := cropW / float64(renderW)
	radX := math.Max(3.0, 3.0*scaleX)
	for y := 0; y < sh; y++ {
		for dx := 0; dx < renderW; dx++ {
			cx := srcStartX + (float64(dx)+0.5)*scaleX - 0.5
			x0, x1 := int(math.Floor(cx-radX)), int(math.Ceil(cx+radX))
			var sum [4]float64
			var wsum float64
			for sx := x0; sx <= x1; sx++ {
				w := lanczos3((float64(sx) - cx) / math.Max(1.0, scaleX))
				if w == 0 {
					continue
				}
				csx := min(max(sx, 0), sw-1)
				p := lin[y*sw+csx]
				for k := 0; k < 4; k++ {
					sum[k] += p[k] * w
				}
				wsum += w
			}
			if wsum != 0 {
				for k := 0; k < 4; k++ {
					tmp[y*renderW+dx][k] = sum[k] / wsum
				}
			}
		}
	}

	buf := make([][4]float64, renderW*renderH)
	scaleY := cropH / float64(renderH)
	radY := math.Max(3.0, 3.0*scaleY)
	for dy := 0; dy < renderH; dy++ {
		cy := srcStartY + (float64(dy)+0.5)*scaleY - 0.5
		y0, y1 := int(math.Floor(cy-radY)), int(math.Ceil(cy+radY))
		for dx := 0; dx < renderW; dx++ {
			var sum [4]float64
			var wsum float64
			for sy := y0; sy <= y1; sy++ {
				w := lanczos3((float64(sy) - cy) / math.Max(1.0, scaleY))
				if w == 0 {
					continue
				}
				csy := min(max(sy, 0), sh-1)
				p := tmp[csy*renderW+dx]
				for k := 0; k < 4; k++ {
					sum[k] += p[k] * w
				}
				wsum += w
			}
			if wsum != 0 {
				for k := 0; k < 4; k++ {
					buf[dy*renderW+dx][k] = sum[k] / wsum
				}
			}
		}
	}

	clamp01 := func(v float64) float64 {
		return math.Min(1, math.Max(0, v))
	}
	toSRGB := func(v float64) uint8 {
		return uint8(math.Round(math.Pow(clamp01(v), 1.0/2.2) * 255.0))
	}

	for dy := 0; dy < renderH; dy++ {
		for dx := 0; dx < renderW; dx++ {
			c := buf[dy*renderW+dx]
			var avg [3]float64
			var cnt float64
			for oy := -1; oy <= 1; oy++ {
				for ox := -1; ox <= 1; ox++ {
					nx, ny := dx+ox, dy+oy
					if nx >= 0 && nx < renderW && ny >= 0 && ny < renderH {
						p := buf[ny*renderW+nx]
						avg[0] += p[0]
						avg[1] += p[1]
						avg[2] += p[2]
						cnt++
					}
				}
			}
			r := toSRGB(c[0] + 0.22*(c[0]-avg[0]/cnt))
			g := toSRGB(c[1] + 0.22*(c[1]-avg[1]/cnt))
			b := toSRGB(c[2] + 0.22*(c[2]-avg[2]/cnt))
			al := uint8(248)
			if !opaqueSrc {
				al = uint8(math.Round(clamp01(c[3]) * 255.0))
			}
			out.SetNRGBA(renderX+dx, renderY+dy, color.NRGBA{r, g, b, al})
		}
	}
	return out
}

func unpack565(c uint16) [3]int {
	r5 := int((c >> 11) & 31)
	g6 := int((c >> 5) & 63)
	b5 := int(c & 31)
	return [3]int{
		(r5 << 3) | (r5 >> 2),
		(g6 << 2) | (g6 >> 4),
		(b5 << 3) | (b5 >> 2),
	}
}

func pack565(r, g, b int) uint16 {
	clamp := func(v, mx int) int {
		if v < 0 {
			return 0
		}
		if v > mx {
			return mx
		}
		return v
	}
	r5 := clamp((r*31+127)/255, 31)
	g6 := clamp((g*63+127)/255, 63)
	b5 := clamp((b*31+127)/255, 31)
	return uint16((r5 << 11) | (g6 << 5) | b5)
}

func encodeDXT5Image(img *image.NRGBA, w, h int) []byte {
	out := make([]byte, 0, (w/4)*(h/4)*16)
	for ty := 0; ty < h/4; ty++ {
		for tx := 0; tx < w/4; tx++ {
			var px [16][3]int
			var al [16]uint8
			for py := 0; py < 4; py++ {
				for ppx := 0; ppx < 4; ppx++ {
					c := img.NRGBAAt(tx*4+ppx, ty*4+py)
					i := py*4 + ppx
					px[i] = [3]int{int(c.R), int(c.G), int(c.B)}
					al[i] = c.A
				}
			}
			blk := encodeDXT5Block(px, al)
			out = append(out, blk[:]...)
		}
	}
	return out
}

func encodeDXT5Alpha(al [16]uint8) [8]byte {
	var out [8]byte
	minA, maxA := al[0], al[0]
	for _, a := range al[1:] {
		if a < minA {
			minA = a
		}
		if a > maxA {
			maxA = a
		}
	}
	if minA == maxA {
		out[0], out[1] = minA, maxA
		return out
	}
	a0, a1 := maxA, minA
	out[0], out[1] = a0, a1
	var lut [8]int
	lut[0], lut[1] = int(a0), int(a1)
	for i := 1; i <= 6; i++ {
		lut[i+1] = ((7-i)*int(a0) + i*int(a1) + 3) / 7
	}
	var bits uint64
	for i, a := range al {
		bestIdx, bestErr := 0, 1<<30
		for k, lv := range lut {
			d := int(a) - lv
			if d*d < bestErr {
				bestErr = d * d
				bestIdx = k
			}
		}
		bits |= uint64(bestIdx) << (3 * i)
	}
	for i := 0; i < 6; i++ {
		out[2+i] = byte(bits >> (8 * i))
	}
	return out
}

func encodeDXT5Block(px [16][3]int, al [16]uint8) [16]byte {
	var mean [3]float64
	for _, p := range px {
		mean[0] += float64(p[0])
		mean[1] += float64(p[1])
		mean[2] += float64(p[2])
	}
	mean[0] /= 16
	mean[1] /= 16
	mean[2] /= 16

	minC, maxC := px[0], px[0]
	var axis [3]float64
	bestD2 := -1.0
	for _, p := range px {
		dx, dy, dz := float64(p[0])-mean[0], float64(p[1])-mean[1], float64(p[2])-mean[2]
		d2 := dx*dx + dy*dy + dz*dz
		if d2 > bestD2 {
			bestD2 = d2
			axis = [3]float64{dx, dy, dz}
		}
		for k := 0; k < 3; k++ {
			if p[k] < minC[k] {
				minC[k] = p[k]
			}
			if p[k] > maxC[k] {
				maxC[k] = p[k]
			}
		}
	}
	for it := 0; it < 6; it++ {
		var nxt [3]float64
		for _, p := range px {
			dx, dy, dz := float64(p[0])-mean[0], float64(p[1])-mean[1], float64(p[2])-mean[2]
			dot := dx*axis[0] + dy*axis[1] + dz*axis[2]
			nxt[0] += dot * dx
			nxt[1] += dot * dy
			nxt[2] += dot * dz
		}
		norm := math.Sqrt(nxt[0]*nxt[0] + nxt[1]*nxt[1] + nxt[2]*nxt[2])
		if norm < 1e-6 {
			break
		}
		axis = [3]float64{nxt[0] / norm, nxt[1] / norm, nxt[2] / norm}
	}

	minProj, maxProj := 1e18, -1e18
	epMin, epMax := px[0], px[0]
	if math.Sqrt(axis[0]*axis[0]+axis[1]*axis[1]+axis[2]*axis[2]) > 0.1 {
		for _, p := range px {
			dx, dy, dz := float64(p[0])-mean[0], float64(p[1])-mean[1], float64(p[2])-mean[2]
			proj := dx*axis[0] + dy*axis[1] + dz*axis[2]
			if proj < minProj {
				minProj = proj
				epMin = p
			}
			if proj > maxProj {
				maxProj = proj
				epMax = p
			}
		}
	} else {
		epMin, epMax = minC, maxC
	}

	c0 := pack565(epMax[0], epMax[1], epMax[2])
	c1 := pack565(epMin[0], epMin[1], epMin[2])

	evalPalette := func(ca, cb uint16) (uint32, int) {
		if ca < cb {
			ca, cb = cb, ca
		}
		u0, u1 := unpack565(ca), unpack565(cb)
		var pal [4][3]int
		pal[0], pal[1] = u0, u1
		if ca == cb {
			pal[2], pal[3] = u0, u0
		} else {
			for k := 0; k < 3; k++ {
				pal[2][k] = (2*u0[k] + u1[k] + 1) / 3
				pal[3][k] = (u0[k] + 2*u1[k] + 1) / 3
			}
		}
		var bits uint32
		totalErr := 0
		for i, p := range px {
			bestIdx, bestE := 0, 1<<30
			for k := 0; k < 4; k++ {
				dr, dg, db := p[0]-pal[k][0], p[1]-pal[k][1], p[2]-pal[k][2]
				e := dr*dr*2 + dg*dg*4 + db*db
				if e < bestE {
					bestE = e
					bestIdx = k
				}
			}
			bits |= uint32(bestIdx) << (2 * i)
			totalErr += bestE
		}
		return bits, totalErr
	}

	if c0 < c1 {
		c0, c1 = c1, c0
	}
	bestBits, bestErr := evalPalette(c0, c1)
	for pass := 0; pass < 2; pass++ {
		improved := true
		for improved {
			improved = false
			for _, shift := range []int{-1, 1} {
				for which := 0; which < 2; which++ {
					for ch := 0; ch < 3; ch++ {
						u := unpack565(c0)
						if which == 1 {
							u = unpack565(c1)
						}
						u[ch] += shift * 8
						if ch == 1 {
							u[ch] += shift * -4
						}
						cand := pack565(u[0], u[1], u[2])
						ca, cb := c0, c1
						if which == 0 {
							ca = cand
						} else {
							cb = cand
						}
						if ca < cb {
							ca, cb = cb, ca
						}
						bits, err := evalPalette(ca, cb)
						if err < bestErr {
							bestErr, c0, c1, bestBits, improved = err, ca, cb, bits, true
						}
					}
				}
			}
		}
	}

	var out [16]byte
	alphaBlk := encodeDXT5Alpha(al)
	copy(out[:8], alphaBlk[:])
	binary.LittleEndian.PutUint16(out[8:10], c0)
	binary.LittleEndian.PutUint16(out[10:12], c1)
	binary.LittleEndian.PutUint32(out[12:16], bestBits)
	return out
}

func decodeDXT5(src []byte, w, h int, opaquePreview bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	off := 0
	for ty := 0; ty < h/4; ty++ {
		for tx := 0; tx < w/4; tx++ {
			blk := src[off : off+16]
			off += 16
			a0, a1 := blk[0], blk[1]
			var alphas [8]uint8
			alphas[0], alphas[1] = a0, a1
			if a0 > a1 {
				for i := 1; i <= 6; i++ {
					alphas[i+1] = uint8((int(7-i)*int(a0) + i*int(a1)) / 7)
				}
			} else {
				for i := 1; i <= 4; i++ {
					alphas[i+1] = uint8((int(5-i)*int(a0) + i*int(a1)) / 5)
				}
				alphas[6], alphas[7] = 0, 255
			}
			var aBits uint64
			for i := 0; i < 6; i++ {
				aBits |= uint64(blk[2+i]) << (8 * i)
			}
			c0 := binary.LittleEndian.Uint16(blk[8:10])
			c1 := binary.LittleEndian.Uint16(blk[10:12])
			u0, u1 := unpack565(c0), unpack565(c1)
			var pal [4][3]uint8
			pal[0] = [3]uint8{uint8(u0[0]), uint8(u0[1]), uint8(u0[2])}
			pal[1] = [3]uint8{uint8(u1[0]), uint8(u1[1]), uint8(u1[2])}
			if c0 > c1 {
				for k := 0; k < 3; k++ {
					pal[2][k] = uint8((2*u0[k] + u1[k] + 1) / 3)
					pal[3][k] = uint8((u0[k] + 2*u1[k] + 1) / 3)
				}
			} else {
				for k := 0; k < 3; k++ {
					pal[2][k] = uint8((u0[k] + u1[k]) / 2)
					pal[3][k] = 0
				}
			}
			cBits := binary.LittleEndian.Uint32(blk[12:16])
			for py := 0; py < 4; py++ {
				for px := 0; px < 4; px++ {
					pi := py*4 + px
					al := alphas[(aBits>>(3*pi))&7]
					if opaquePreview && al >= 45 {
						// Xbox original plates encode specular shine in alpha [61..244]; keep them readable in UI thumbnails.
						al = 255
					}
					rgb := pal[(cBits>>(2*pi))&3]
					img.SetNRGBA(tx*4+px, ty*4+py, color.NRGBA{rgb[0], rgb[1], rgb[2], al})
				}
			}
		}
	}
	return img
}

const (
	udataTitleRel        = `game\hdd\E\UDATA\4d53004b`
	profileSigSize       = 20
	profileVersionOff    = 0x14
	profileExpectedVer   = 5
	profilePlateTextOff  = 0x48
	profilePlateTextLen  = 20 // 10 UTF-16LE slots (up to 9 chars + null)
	profileStyleOff      = 0x5C
	profileMinSize       = 0x60
	MaxProfilePlateChars = 9
)

var validProfileIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// ProfilePlateView describes one PGR2 player profile save and its editable license plate number.
type ProfilePlateView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	PlateText    string `json:"plateText"`
	StyleIndex   uint32 `json:"styleIndex"`
	StylePlateID string `json:"stylePlateId,omitempty"`
	SignatureOK  bool   `json:"signatureOk"`
}

func cityOrderPlateIDs(gameDir string) []string {
	_, citiesPath, _, _ := GameFiles(gameDir)
	iniText, err := readUTF16LEFile(citiesPath)
	if err != nil {
		return nil
	}
	byIniKey := make(map[string]string, len(Catalog))
	for _, spec := range Catalog {
		if spec.IniKey != "" {
			byIniKey[strings.ToLower(spec.IniKey)] = spec.ID
		}
	}
	var order []string
	for _, line := range strings.Split(strings.ReplaceAll(iniText, "\r", ""), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trimmed), "licenceplate") {
			if _, val, ok := strings.Cut(trimmed, "="); ok {
				if id, found := byIniKey[strings.ToLower(strings.TrimSpace(val))]; found {
					order = append(order, id)
				}
			}
		}
	}
	return order
}

func signProfileSave(payload []byte) []byte {
	mac := hmac.New(sha1.New, make([]byte, 16))
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

func decodeUTF16LEZ(raw []byte) string {
	n := len(raw) / 2
	units := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		v := binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		if v == 0 {
			break
		}
		units = append(units, v)
	}
	return string(utf16.Decode(units))
}

func encodeUTF16LEFixed(text string, byteLen int) ([]byte, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("escribe al menos 1 carácter para la placa")
	}
	for _, r := range text {
		if r < 0x20 || unicode.IsControl(r) {
			return nil, errors.New("la placa contiene caracteres no válidos")
		}
	}
	units := utf16.Encode([]rune(text))
	maxUnits := (byteLen / 2) - 1
	if len(units) > maxUnits {
		return nil, fmt.Errorf("máximo %d caracteres en la matrícula (pusiste %d)", maxUnits, len(units))
	}
	out := make([]byte, byteLen)
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], u)
	}
	return out, nil
}

func readSaveMetaName(profileDir string) string {
	raw, err := os.ReadFile(filepath.Join(profileDir, "SaveMeta.xbx"))
	if err != nil {
		return ""
	}
	var text string
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		text = decodeUTF16LEZ(raw[2:])
	} else {
		text = string(raw)
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if strings.HasPrefix(line, "Name=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "Name="))
		}
	}
	return ""
}

// ListProfilePlates scans PGR2 UDATA profiles and returns each profile's saved license plate text.
func ListProfilePlates(gameDir string) ([]ProfilePlateView, error) {
	baseDir := filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(udataTitleRel, `\`, "/")))
	entries, err := os.ReadDir(baseDir)
	if errors.Is(err, os.ErrNotExist) {
		return []ProfilePlateView{}, nil
	}
	if err != nil {
		return nil, err
	}

	order := cityOrderPlateIDs(gameDir)
	out := make([]ProfilePlateView, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() || !validProfileIDRe.MatchString(ent.Name()) {
			continue
		}
		profDir := filepath.Join(baseDir, ent.Name())
		sav, err := os.ReadFile(filepath.Join(profDir, "Profile.Sav"))
		if err != nil || len(sav) < profileMinSize {
			continue
		}
		ver := binary.LittleEndian.Uint32(sav[profileVersionOff : profileVersionOff+4])
		if ver != profileExpectedVer {
			continue
		}
		name := readSaveMetaName(profDir)
		if name == "" {
			name = ent.Name()
		}
		styleIdx := binary.LittleEndian.Uint32(sav[profileStyleOff : profileStyleOff+4])
		var stylePlateID string
		if int(styleIdx) < len(order) {
			stylePlateID = order[styleIdx]
		}
		out = append(out, ProfilePlateView{
			ID:           ent.Name(),
			Name:         name,
			PlateText:    decodeUTF16LEZ(sav[profilePlateTextOff : profilePlateTextOff+profilePlateTextLen]),
			StyleIndex:   styleIdx,
			StylePlateID: stylePlateID,
			SignatureOK:  bytes.Equal(sav[:profileSigSize], signProfileSave(sav[profileSigSize:])),
		})
	}
	return out, nil
}

// UpdateProfilePlateStyle updates the selected 11-city plate style index inside Profile.Sav.
func UpdateProfilePlateStyle(gameDir, profileID, plateID string) error {
	id := strings.TrimSpace(profileID)
	if !validProfileIDRe.MatchString(id) {
		return errors.New("perfil de PGR2 inválido")
	}
	order := cityOrderPlateIDs(gameDir)
	targetIdx := -1
	normPlate := strings.ToLower(strings.TrimSpace(plateID))
	for i, pid := range order {
		if pid == normPlate {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return errors.New("esta ranura extra no tiene un estilo seleccionable en el perfil")
	}
	savPath := filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(udataTitleRel, `\`, "/")), id, "Profile.Sav")
	sav, err := os.ReadFile(savPath)
	if err != nil {
		return fmt.Errorf("no se encontró el perfil (%w)", err)
	}
	if len(sav) < profileMinSize || binary.LittleEndian.Uint32(sav[profileVersionOff:profileVersionOff+4]) != profileExpectedVer {
		return errors.New("formato de Profile.Sav no compatible")
	}
	binary.LittleEndian.PutUint32(sav[profileStyleOff:profileStyleOff+4], uint32(targetIdx))
	copy(sav[:profileSigSize], signProfileSave(sav[profileSigSize:]))
	if err := writeAtomic(savPath, sav); err != nil {
		return fmt.Errorf("no se pudo guardar el perfil (cierra PGR2 si está abierto): %w", err)
	}
	return nil
}

// UpdateProfilePlateText updates the license plate string in a PGR2 Profile.Sav and re-signs its HMAC-SHA1 header.
func UpdateProfilePlateText(gameDir, profileID, plateText string) error {
	id := strings.TrimSpace(profileID)
	if !validProfileIDRe.MatchString(id) {
		return errors.New("perfil de PGR2 inválido")
	}
	encoded, err := encodeUTF16LEFixed(plateText, profilePlateTextLen)
	if err != nil {
		return err
	}
	savPath := filepath.Join(gameDir, filepath.FromSlash(strings.ReplaceAll(udataTitleRel, `\`, "/")), id, "Profile.Sav")
	sav, err := os.ReadFile(savPath)
	if err != nil {
		return fmt.Errorf("no se encontró el perfil (%w)", err)
	}
	if len(sav) < profileMinSize || binary.LittleEndian.Uint32(sav[profileVersionOff:profileVersionOff+4]) != profileExpectedVer {
		return errors.New("formato de Profile.Sav no compatible")
	}

	copy(sav[profilePlateTextOff:profilePlateTextOff+profilePlateTextLen], encoded)
	copy(sav[:profileSigSize], signProfileSave(sav[profileSigSize:]))
	if err := writeAtomic(savPath, sav); err != nil {
		return fmt.Errorf("no se pudo guardar el perfil (cierra PGR2 si está abierto): %w", err)
	}
	return nil
}
