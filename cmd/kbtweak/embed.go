package main

import (
	"bytes"
	_ "embed"
)

//go:embed assets/d3d9.dll
var embeddedProxyDLL []byte

//go:embed assets/kbshops.exe
var embeddedKBShops []byte

var (
	proxySigNew = []byte("KBTWEAK_D3D9_PROXY_V1")
	proxySigOld = []byte("expbar loaded, real d3d9")
)

// isOurProxyDLL returns true if data is our KBTweaks d3d9.dll (current or legacy expbar build).
// Prevents accidentally overwriting or deleting a third-party d3d9.dll (DXVK, ReShade, ENB, etc.).
func isOurProxyDLL(data []byte) bool {
	return bytes.Contains(data, proxySigNew) || bytes.Contains(data, proxySigOld)
}
