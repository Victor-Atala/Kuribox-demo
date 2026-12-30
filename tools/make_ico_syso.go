package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"unicode/utf16"
)

func utf16z(s string) []byte {
	enc := utf16.Encode([]rune(s + "\x00"))
	b := make([]byte, len(enc)*2)
	for i, u := range enc {
		binary.LittleEndian.PutUint16(b[i*2:], u)
	}
	return b
}

func makeVerBlock(key string, val []byte, valLen uint16, wType uint16, children ...[]byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint16(0)) // wLength placeholder
	_ = binary.Write(&b, binary.LittleEndian, valLen)
	_ = binary.Write(&b, binary.LittleEndian, wType)
	b.Write(utf16z(key))
	align4(&b)
	if len(val) > 0 {
		b.Write(val)
	}
	for _, ch := range children {
		align4(&b)
		b.Write(ch)
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out[0:2], uint16(len(out)))
	return out
}

func makeStringEntry(key, val string) []byte {
	vb := utf16z(val)
	return makeVerBlock(key, vb, uint16(len(vb)/2), 1)
}

func buildVersionInfo() []byte {
	// VS_FIXEDFILEINFO for 1.6.0.0
	var ffi bytes.Buffer
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0xFEEF04BD)) // dwSignature
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00010000)) // dwStrucVersion
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00010006)) // dwFileVersionMS (1.6)
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00000000)) // dwFileVersionLS (0.0)
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00010006)) // dwProductVersionMS
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00000000)) // dwProductVersionLS
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x0000003F)) // dwFileFlagsMask
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00000000)) // dwFileFlags
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00040004)) // VOS_NT_WINDOWS32
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0x00000001)) // VFT_APP
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0))          // dwFileSubtype
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0))          // dwFileDateMS
	_ = binary.Write(&ffi, binary.LittleEndian, uint32(0))          // dwFileDateLS

	strTable := makeVerBlock("040904B0", nil, 0, 1,
		makeStringEntry("CompanyName", "Kuribox"),
		makeStringEntry("FileDescription", "Kuribox — Xbox Dashboard Launcher"),
		makeStringEntry("FileVersion", "1.6.0.0"),
		makeStringEntry("InternalName", "Kuribox"),
		makeStringEntry("OriginalFilename", "Kuribox.exe"),
		makeStringEntry("ProductName", "Kuribox"),
		makeStringEntry("ProductVersion", "1.6.0.0"),
	)
	sfi := makeVerBlock("StringFileInfo", nil, 0, 1, strTable)

	var trans [4]byte
	binary.LittleEndian.PutUint16(trans[0:2], 0x0409)
	binary.LittleEndian.PutUint16(trans[2:4], 0x04B0)
	vEntry := makeVerBlock("Translation", trans[:], 4, 0)
	vfi := makeVerBlock("VarFileInfo", nil, 0, 1, vEntry)

	return makeVerBlock("VS_VERSION_INFO", ffi.Bytes(), uint16(ffi.Len()), 0, sfi, vfi)
}

const appManifestXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity version="1.6.0.0" processorArchitecture="amd64" name="Kuribox.Launcher" type="win32"/>
  <description>Kuribox Xbox Dashboard Launcher</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
</assembly>
`

type icoDirEntry struct {
	Width       byte
	Height      byte
	ColorCount  byte
	Reserved    byte
	Planes      uint16
	BitCount    uint16
	BytesInRes  uint32
	ImageOffset uint32
}

type resBlob struct {
	ResType uint16
	ResID   uint16
	Data    []byte
}

func align4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

func buildRsrcSection(blobs []resBlob) ([]byte, []uint32) {
	byType := map[uint16][]resBlob{}
	for _, bl := range blobs {
		byType[bl.ResType] = append(byType[bl.ResType], bl)
	}
	var types []uint16
	for t := range byType {
		types = append(types, t)
	}
	sort.Slice(types, func(i, j int) bool { return types[i] < types[j] })
	for _, t := range types {
		sort.Slice(byType[t], func(i, j int) bool { return byType[t][i].ResID < byType[t][j].ResID })
	}

	// Layout: root dir -> type dirs (level 2) -> lang dirs (level 3, lang=0x0409) -> data entries -> raw payloads.
	var dirBuf bytes.Buffer
	type dirEntryRef struct {
		entryOff int
		id       uint16
		isDir    bool
	}
	writeDirHdr := func(nID int) {
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))          // Characteristics
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))          // TimeDateStamp
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint16(0))          // MajorVersion
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint16(0))          // MinorVersion
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint16(0))          // NumberOfNamedEntries
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint16(uint16(nID)))
	}

	writeDirHdr(len(types))
	typeRefs := make([]dirEntryRef, len(types))
	for i, t := range types {
		typeRefs[i] = dirEntryRef{entryOff: dirBuf.Len(), id: t, isDir: true}
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(t))
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))
	}

	type idRef struct {
		entryOff int
		blob     resBlob
	}
	var idRefs []idRef
	for i, t := range types {
		subStart := uint32(dirBuf.Len())
		binary.LittleEndian.PutUint32(dirBuf.Bytes()[typeRefs[i].entryOff+4:], 0x80000000|subStart)
		list := byType[t]
		writeDirHdr(len(list))
		for _, bl := range list {
			ref := idRef{entryOff: dirBuf.Len(), blob: bl}
			idRefs = append(idRefs, ref)
			_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(bl.ResID))
			_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))
		}
	}

	langEntryOffs := make([]int, len(idRefs))
	for i := range idRefs {
		subStart := uint32(dirBuf.Len())
		binary.LittleEndian.PutUint32(dirBuf.Bytes()[idRefs[i].entryOff+4:], 0x80000000|subStart)
		writeDirHdr(1)
		langEntryOffs[i] = dirBuf.Len()
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0x0409)) // en-US
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))
	}

	dataEntryOffs := make([]int, len(idRefs))
	relocOffs := make([]uint32, len(idRefs))
	for i, ref := range idRefs {
		dOff := uint32(dirBuf.Len())
		binary.LittleEndian.PutUint32(dirBuf.Bytes()[langEntryOffs[i]+4:], dOff)
		dataEntryOffs[i] = dirBuf.Len()
		relocOffs[i] = dOff // OffsetToData field is relocated with IMAGE_REL_AMD64_ADDR32NB (type 3)
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(len(ref.blob.Data)))
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&dirBuf, binary.LittleEndian, uint32(0))
	}

	for i, ref := range idRefs {
		align4(&dirBuf)
		payloadOff := uint32(dirBuf.Len())
		binary.LittleEndian.PutUint32(dirBuf.Bytes()[dataEntryOffs[i]:], payloadOff)
		dirBuf.Write(ref.blob.Data)
	}
	align4(&dirBuf)
	return dirBuf.Bytes(), relocOffs
}

func writeCOFFRsrc(outPath string, rsrcData []byte, relocOffs []uint32) error {
	// IMAGE_FILE_HEADER (20) + 1 IMAGE_SECTION_HEADER (40) = 60 bytes
	const rawPtr = uint32(60)
	relocPtr := rawPtr + uint32(len(rsrcData))
	symPtr := relocPtr + uint32(len(relocOffs)*10)

	var out bytes.Buffer
	// IMAGE_FILE_HEADER (AMD64 = 0x8664)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0x8664))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // NumberOfSections
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(&out, binary.LittleEndian, symPtr)
	_ = binary.Write(&out, binary.LittleEndian, uint32(1)) // NumberOfSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // SizeOfOptionalHeader
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Characteristics

	// IMAGE_SECTION_HEADER for ".rsrc"
	var secName [8]byte
	copy(secName[:], ".rsrc")
	out.Write(secName[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))                  // VirtualSize
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))                  // VirtualAddress
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(rsrcData)))      // SizeOfRawData
	_ = binary.Write(&out, binary.LittleEndian, rawPtr)                     // PointerToRawData
	_ = binary.Write(&out, binary.LittleEndian, relocPtr)                   // PointerToRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))                  // PointerToLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(relocOffs)))     // NumberOfRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))                  // NumberOfLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x40000040))         // INITIALIZED_DATA | MEM_READ

	out.Write(rsrcData)
	for _, ro := range relocOffs {
		_ = binary.Write(&out, binary.LittleEndian, ro)        // VirtualAddress
		_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // SymbolTableIndex (".rsrc")
		_ = binary.Write(&out, binary.LittleEndian, uint16(3)) // IMAGE_REL_AMD64_ADDR32NB
	}

	// Single symbol ".rsrc" (18 bytes) + empty string table (4 bytes)
	out.Write(secName[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))    // Value
	_ = binary.Write(&out, binary.LittleEndian, int16(1))     // SectionNumber
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))    // Type
	out.WriteByte(3)                                          // StorageClass: IMAGE_SYM_CLASS_STATIC
	out.WriteByte(0)                                          // NumberOfAuxSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))    // String table size

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(outPath, out.Bytes(), 0o644)
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: make_ico_syso <input.ico> <out.syso>")
		os.Exit(1)
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	if len(raw) < 6 || binary.LittleEndian.Uint16(raw[0:2]) != 0 || binary.LittleEndian.Uint16(raw[2:4]) != 1 {
		panic("invalid .ico header")
	}
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	var blobs []resBlob
	var grp bytes.Buffer
	_ = binary.Write(&grp, binary.LittleEndian, uint16(0))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(1))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(count))

	for i := 0; i < count; i++ {
		off := 6 + i*16
		var e icoDirEntry
		_ = binary.Read(bytes.NewReader(raw[off:off+16]), binary.LittleEndian, &e)
		imgData := raw[e.ImageOffset : e.ImageOffset+e.BytesInRes]
		iconID := uint16(i + 1)
		blobs = append(blobs, resBlob{ResType: 3, ResID: iconID, Data: imgData}) // RT_ICON

		grp.WriteByte(e.Width)
		grp.WriteByte(e.Height)
		grp.WriteByte(e.ColorCount)
		grp.WriteByte(e.Reserved)
		_ = binary.Write(&grp, binary.LittleEndian, e.Planes)
		_ = binary.Write(&grp, binary.LittleEndian, e.BitCount)
		_ = binary.Write(&grp, binary.LittleEndian, e.BytesInRes)
		_ = binary.Write(&grp, binary.LittleEndian, iconID)
	}
	blobs = append(blobs, resBlob{ResType: 14, ResID: 1, Data: grp.Bytes()}) // RT_GROUP_ICON
	blobs = append(blobs, resBlob{ResType: 16, ResID: 1, Data: buildVersionInfo()})
	blobs = append(blobs, resBlob{ResType: 24, ResID: 1, Data: []byte(appManifestXML)})

	rsrc, relocs := buildRsrcSection(blobs)
	if err := writeCOFFRsrc(os.Args[2], rsrc, relocs); err != nil {
		panic(err)
	}
	fmt.Printf("Wrote COFF resource %s (%d icons, %d bytes)\n", os.Args[2], count, len(rsrc))
}
