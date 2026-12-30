package plates

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func buildSyntheticXPR(t *testing.T) []byte {
	t.Helper()
	hdrSize := 2048
	var buf bytes.Buffer
	buf.Write(make([]byte, hdrSize))
	copy(buf.Bytes()[:4], "XPR0")
	binary.LittleEndian.PutUint32(buf.Bytes()[8:12], uint32(hdrSize))

	dataOff := uint32(0)
	for _, spec := range Catalog {
		pos := 12 + spec.TexIndex*20
		binary.LittleEndian.PutUint32(buf.Bytes()[pos:pos+4], 0x00040001)
		binary.LittleEndian.PutUint32(buf.Bytes()[pos+4:pos+8], dataOff)
		logW := uint32(7) // 128
		logH := uint32(5) // 32
		if spec.Height == 64 {
			logH = 6
		}
		fmtVal := (0x0f << 8) | (logW << 20) | (logH << 24)
		binary.LittleEndian.PutUint32(buf.Bytes()[pos+12:pos+16], fmtVal)

		byteLen := (spec.Width / 4) * (spec.Height / 4) * 16
		fill := make([]byte, byteLen)
		for i := 0; i < byteLen; i += 16 {
			fill[i], fill[i+1] = 240, 240
			binary.LittleEndian.PutUint16(fill[i+8:i+10], 0xF800) // red
			binary.LittleEndian.PutUint16(fill[i+10:i+12], 0x001F)
		}
		buf.Write(fill)
		dataOff += uint32(byteLen)
	}
	binary.LittleEndian.PutUint32(buf.Bytes()[4:8], uint32(buf.Len()))
	return buf.Bytes()
}

func encodeUTF16LE(s string) []byte {
	enc := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(enc)*2)
	out[0], out[1] = 0xFF, 0xFE
	for i, v := range enc {
		binary.LittleEndian.PutUint16(out[2+i*2:], v)
	}
	return out
}

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPlatesInspectApplyAndRestorePerCity(t *testing.T) {
	gameDir := t.TempDir()
	xprPath, citiesPath, xprBak, _ := GameFiles(gameDir)
	if err := os.MkdirAll(filepath.Dir(xprPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(citiesPath), 0o755); err != nil {
		t.Fatal(err)
	}

	origXPR := buildSyntheticXPR(t)
	if err := os.WriteFile(xprPath, origXPR, 0o644); err != nil {
		t.Fatal(err)
	}
	cachedXPRPath := filepath.Join(gameDir, "game", "hdd", "Z", "Frontend", "English_common_resource.xpr")
	if err := os.MkdirAll(filepath.Dir(cachedXPRPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachedXPRPath, origXPR, 0o644); err != nil {
		t.Fatal(err)
	}
	iniContent := `[CITY]
Name = "Hong Kong"
LicencePlate = LicenceHongKong
PlateCol = 0xff000000
PlateName = $IDS_CITY_PLATE_11

[CITY]
Name = "Yokohama"
LicencePlate = LicenceYokohama
PlateCol = 0xff006600
PlateName = $IDS_CITY_PLATE_5
`
	if err := os.WriteFile(citiesPath, encodeUTF16LE(iniContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-seed backup marker? Let EnsureBackup create it on first apply, then ensure second apply doesn't clobber it.
	bluePNG := makeTestPNG(t, 256, 128, color.NRGBA{20, 90, 220, 255})
	if err := ApplyCustomPlate(gameDir, "hongkong", bluePNG, "cover", "#111317", "#EAD29B"); err != nil {
		t.Fatalf("ApplyCustomPlate hongkong failed: %v", err)
	}
	greenPNG := makeTestPNG(t, 300, 100, color.NRGBA{20, 180, 90, 255})
	if err := ApplyCustomPlate(gameDir, "yokohama", greenPNG, "contain", "#181C22", "#FFFFFF"); err != nil {
		t.Fatalf("ApplyCustomPlate yokohama failed: %v", err)
	}
	// Re-apply Hong Kong a second time with different color (tests non-0xff000000 replacement).
	if err := ApplyCustomPlate(gameDir, "hongkong", bluePNG, "stretch", "#000000", "#FFE066"); err != nil {
		t.Fatalf("second ApplyCustomPlate hongkong failed: %v", err)
	}

	bakBytes, err := os.ReadFile(xprBak)
	if err != nil || !bytes.Equal(bakBytes, origXPR) {
		t.Fatalf("backup XPR should stay identical to original")
	}
	liveXPR, err := os.ReadFile(xprPath)
	if err != nil {
		t.Fatal(err)
	}
	cachedXPR, err := os.ReadFile(cachedXPRPath)
	if err != nil || !bytes.Equal(cachedXPR, liveXPR) {
		t.Fatalf("hdd/Z cached XPR was not synced after ApplyCustomPlate")
	}

	list, err := InspectPlates(gameDir)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]PlateView{}
	for _, p := range list {
		byID[p.ID] = p
	}
	if !byID["hongkong"].Customized || byID["hongkong"].CurrentColor != "#FFE066" {
		t.Fatalf("unexpected hongkong state: %+v", byID["hongkong"])
	}
	if !byID["yokohama"].Customized || byID["yokohama"].CurrentColor != "#FFFFFF" {
		t.Fatalf("unexpected yokohama state: %+v", byID["yokohama"])
	}
	if byID["barcelona"].Customized {
		t.Fatalf("untouched barcelona should not be marked customized")
	}

	pngBytes, err := DecodePlatePNG(gameDir, "hongkong", false, true)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil || decoded.Bounds().Dx() != 128 || decoded.Bounds().Dy() != 64 {
		t.Fatalf("unexpected decoded PNG: err=%v bounds=%v", err, decoded.Bounds())
	}

	// Restoring Hong Kong alone must keep Yokohama customized.
	if err := RestorePlate(gameDir, "hongkong"); err != nil {
		t.Fatal(err)
	}
	liveAfter, _ := os.ReadFile(xprPath)
	cachedAfter, _ := os.ReadFile(cachedXPRPath)
	if !bytes.Equal(cachedAfter, liveAfter) {
		t.Fatalf("hdd/Z cached XPR was not synced after RestorePlate")
	}
	listAfter, err := InspectPlates(gameDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range listAfter {
		switch p.ID {
		case "hongkong":
			if p.Customized || p.CurrentColor != "#000000" {
				t.Fatalf("hongkong should be restored: %+v", p)
			}
		case "yokohama":
			if !p.Customized || p.CurrentColor != "#FFFFFF" {
				t.Fatalf("yokohama should remain customized: %+v", p)
			}
		}
	}
}

func buildSyntheticProfileSav(t *testing.T, plateText string, kudos uint32, style uint32) []byte {
	t.Helper()
	sav := make([]byte, 31908)
	binary.LittleEndian.PutUint32(sav[profileVersionOff:profileVersionOff+4], profileExpectedVer)
	binary.LittleEndian.PutUint32(sav[0x18:0x1C], kudos)
	enc, err := encodeUTF16LEFixed(plateText, profilePlateTextLen)
	if err != nil {
		t.Fatal(err)
	}
	copy(sav[profilePlateTextOff:profilePlateTextOff+profilePlateTextLen], enc)
	binary.LittleEndian.PutUint32(sav[profileStyleOff:profileStyleOff+4], style)
	mac := hmac.New(sha1.New, make([]byte, 16))
	_, _ = mac.Write(sav[profileSigSize:])
	copy(sav[:profileSigSize], mac.Sum(nil))
	return sav
}

func TestListAndUpdateProfilePlateText(t *testing.T) {
	gameDir := t.TempDir()

	// Empty UDATA returns zero profiles cleanly without error.
	emptyProfs, err := ListProfilePlates(gameDir)
	if err != nil || len(emptyProfs) != 0 {
		t.Fatalf("expected empty profile list, got %v err=%v", emptyProfs, err)
	}

	profID := "00610F671B1D"
	profDir := filepath.Join(gameDir, "game", "hdd", "E", "UDATA", "4d53004b", profID)
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	savPath := filepath.Join(profDir, "Profile.Sav")
	if err := os.WriteFile(savPath, buildSyntheticProfileSav(t, "PGR 2", 85578, 7), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profDir, "SaveMeta.xbx"), encodeUTF16LE("Name=Atala\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	profs, err := ListProfilePlates(gameDir)
	if err != nil || len(profs) != 1 {
		t.Fatalf("expected 1 profile, got %+v err=%v", profs, err)
	}
	if profs[0].Name != "Atala" || profs[0].PlateText != "PGR 2" || profs[0].StyleIndex != 7 || !profs[0].SignatureOK {
		t.Fatalf("unexpected profile view: %+v", profs[0])
	}

	if err := UpdateProfilePlateText(gameDir, profID, "ATALA 01"); err != nil {
		t.Fatalf("UpdateProfilePlateText failed: %v", err)
	}

	updated, err := ListProfilePlates(gameDir)
	if err != nil || len(updated) != 1 || updated[0].PlateText != "ATALA 01" || !updated[0].SignatureOK {
		t.Fatalf("unexpected updated profile: %+v err=%v", updated, err)
	}
	raw, _ := os.ReadFile(savPath)
	if gotKudos := binary.LittleEndian.Uint32(raw[0x18:0x1C]); gotKudos != 85578 {
		t.Fatalf("kudos overwritten: got %d want 85578", gotKudos)
	}

	// Reject oversized plate text (>9 chars) and unsafe profileId traversal.
	if err := UpdateProfilePlateText(gameDir, profID, "1234567890"); err == nil {
		t.Fatalf("expected error for >9 character plate text")
	}
	if err := UpdateProfilePlateText(gameDir, "../evil", "OK"); err == nil {
		t.Fatalf("expected error for unsafe profileId")
	}

	// Style index maps to Cities.Ini [CITY] order; switching to Yokohama sets index 1 and keeps signature valid.
	_, citiesPath, _, _ := GameFiles(gameDir)
	if err := os.MkdirAll(filepath.Dir(citiesPath), 0o755); err != nil {
		t.Fatal(err)
	}
	ini := "[CITY]\r\nLicencePlate = LicenceHongKong\r\nPlateCol = 0xff000000\r\n\r\n[CITY]\r\nLicencePlate = LicenceYokohama\r\nPlateCol = 0xff006600\r\n"
	if err := os.WriteFile(citiesPath, encodeUTF16LE(ini), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpdateProfilePlateStyle(gameDir, profID, "yokohama"); err != nil {
		t.Fatalf("UpdateProfilePlateStyle failed: %v", err)
	}
	styled, err := ListProfilePlates(gameDir)
	if err != nil || len(styled) != 1 || styled[0].StyleIndex != 1 || styled[0].StylePlateID != "yokohama" || !styled[0].SignatureOK || styled[0].PlateText != "ATALA 01" {
		t.Fatalf("unexpected styled profile: %+v err=%v", styled, err)
	}
	if err := UpdateProfilePlateStyle(gameDir, profID, "california"); err == nil {
		t.Fatalf("expected error for non-selectable extra slot")
	}
}
