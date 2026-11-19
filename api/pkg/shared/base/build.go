package base

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"os"
	"sync"
)

// selfBuild is the sha256 of this process's own program, read once. A node
// sends it in Hello so the master can tell whether it holds a newer build
// (the Update button of the Nodes page).
var selfBuild = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("build: %v", err)
		return ""
	}
	f, err := os.Open(exe)
	if err != nil {
		log.Printf("build: %v", err)
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		log.Printf("build: %v", err)
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
})
