//go:build androidjni

// Android JNI entrypoints for the embedded cognos daemon (libcognos.so).
//
// Build (CI, android job):
//
//	GOOS=android GOARCH=arm64 CGO_ENABLED=1 \
//	CC=$NDK/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android27-clang \
//	go build -buildmode=c-shared -tags "sqlite_fts5 androidjni" \
//	  -o android/app/src/main/jniLibs/arm64-v8a/libcognos.so ./android/jni
//
// Native methods are registered by jni.c in JNI_OnLoad against
// com/cognos/data/daemon/NativeDaemon. Keep this Go file's C preamble limited
// to declarations: CGo duplicates the preamble when a file uses //export.
package main

/*
#cgo CFLAGS: -I${SRCDIR}
*/
import "C"

import (
	"context"
	"log"
	"sync"
	"time"
	"unsafe"

	"cognos/internal/daemon"
)

var (
	mu     sync.Mutex
	handle *daemon.Handle
)

//export CognosStartDaemon
func CognosStartDaemon(dataDirC, addrC, tokenC *C.char) C.int {
	mu.Lock()
	defer mu.Unlock()
	if handle != nil {
		return 0 // already running: idempotent start
	}
	h, err := daemon.Start(daemon.Options{
		Addr:    C.GoString(addrC),
		DataDir: C.GoString(dataDirC),
		Token:   C.GoString(tokenC),
	})
	if err != nil {
		log.Printf("jni daemon start failed: %v", err)
		return -1
	}
	handle = h
	go func() {
		err := h.Wait()
		if err != nil {
			log.Printf("jni daemon exited: %v", err)
		}
		mu.Lock()
		if handle == h {
			handle = nil
		}
		mu.Unlock()
	}()
	return 0
}

//export CognosStopDaemon
func CognosStopDaemon() {
	mu.Lock()
	h := handle
	handle = nil
	mu.Unlock()
	if h == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = h.Stop(ctx)
}

//export CognosDaemonRunning
func CognosDaemonRunning() C.int {
	mu.Lock()
	defer mu.Unlock()
	if handle != nil {
		return 1
	}
	return 0
}

func main() {
	// c-shared libraries never run main(); present for `go vet`/host builds.
	_ = unsafe.Pointer(nil)
}
