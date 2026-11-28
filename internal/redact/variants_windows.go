//go:build windows

package redact

import (
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procGetOEMCP         = modKernel32.NewProc("GetOEMCP")
	procWideCharToMultiB = modKernel32.NewProc("WideCharToMultiByte")
)

const wcNoBestFitChars = 0x400

// isASCII reports whether s has only bytes below 0x80.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// activeCodePages are the code pages a child may print in: the console output code
// page (0 when there is no console), the OEM code page and the ANSI code page.
func activeCodePages() []uint32 {
	var cps []uint32
	if cp, err := windows.GetConsoleOutputCP(); err == nil && cp != 0 {
		cps = append(cps, cp)
	}
	if cp, _, _ := procGetOEMCP.Call(); cp != 0 {
		cps = append(cps, uint32(cp))
	}
	if cp := windows.GetACP(); cp != 0 {
		cps = append(cps, cp)
	}
	return cps
}

// encodingVariants returns the UTF-16LE form and the lossless code-page forms of a
// value that is not pure ASCII. Pure ASCII values need no variants: every code page
// and UTF-8 agree on them.
func encodingVariants(value string) [][]byte {
	if isASCII(value) {
		return nil
	}
	return variantsFor(value, activeCodePages())
}

func variantsFor(value string, cps []uint32) [][]byte {
	wide := utf16.Encode([]rune(value))
	out := make([][]byte, 0, len(cps)+1)
	u16 := make([]byte, 0, len(wide)*2)
	for _, w := range wide {
		u16 = append(u16, byte(w), byte(w>>8))
	}
	out = append(out, u16)
	for _, cp := range cps {
		if b, ok := encodeCodePage(cp, wide); ok {
			out = append(out, b)
		}
	}
	return out
}

// encodeCodePage converts UTF-16 text to the code page, reporting ok only when no
// character needed a substitute (no best-fit mapping, no default character).
// UTF-8 (already matched) and the code pages that do not support the lossless check
// (UTF-7, ISO-2022, ISCII, ...) are skipped.
func encodeCodePage(cp uint32, wide []uint16) ([]byte, bool) {
	if len(wide) == 0 {
		return nil, false
	}
	var flags uintptr = wcNoBestFitChars
	checkDefault := true
	switch {
	case cp == 65001 || cp == 65000 || cp == 42 || cp == 0:
		return nil, false
	case cp == 54936: // GB18030 maps every character; the flag is not allowed
		flags, checkDefault = 0, false
	case cp >= 50220 && cp <= 50229, cp >= 57002 && cp <= 57011:
		return nil, false
	}
	// used is a heap value so its address stays valid across the call; pointers are
	// converted to uintptr inside the call expression (the unsafe.Pointer rule for syscalls).
	used := new(int32)
	call := func(dst *byte, dstLen uintptr) uintptr {
		var du, up unsafe.Pointer
		if checkDefault {
			up = unsafe.Pointer(used)
		}
		du = unsafe.Pointer(dst)
		n, _, _ := procWideCharToMultiB.Call(uintptr(cp), flags,
			uintptr(unsafe.Pointer(&wide[0])), uintptr(len(wide)),
			uintptr(du), dstLen, 0, uintptr(up))
		return n
	}
	n := call(nil, 0)
	if n == 0 {
		return nil, false
	}
	buf := make([]byte, n)
	*used = 0
	if call(&buf[0], n) != n || *used != 0 {
		return nil, false
	}
	return buf, true
}
