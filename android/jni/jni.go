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
// Native methods register in JNI_OnLoad (C preamble below) against
// com/cognos/data/daemon/NativeDaemon, so Kotlin @JvmStatic names never
// depend on mangled JNI symbol spelling. Errors are return codes, never
// panics across the boundary: 0 = ok, negative = failure stage.
package main

/*
#cgo CFLAGS: -I${SRCDIR}
#include <jni.h>
#include <stdlib.h>
#include <string.h>

int CognosStartDaemon(const char* dataDir, const char* addr, const char* token);
void CognosStopDaemon(void);
int CognosDaemonRunning(void);

static const char* getStr(JNIEnv* env, jstring s) {
	if (s == NULL) return "";
	return (*env)->GetStringUTFChars(env, s, NULL);
}
static void relStr(JNIEnv* env, jstring s, const char* p) {
	if (s != NULL && p != NULL && *p != '\0') (*env)->ReleaseStringUTFChars(env, s, p);
}

static jint cognos_start(JNIEnv* env, jclass clazz, jstring dataDir, jstring addr, jstring token) {
	const char* d = getStr(env, dataDir);
	const char* a = getStr(env, addr);
	const char* t = getStr(env, token);
	jint r = (jint)CognosStartDaemon(d, a, t);
	relStr(env, dataDir, d);
	relStr(env, addr, a);
	relStr(env, token, t);
	return r;
}
static void cognos_stop(JNIEnv* env, jclass clazz) { CognosStopDaemon(); }
static jint cognos_running(JNIEnv* env, jclass clazz) { return (jint)CognosDaemonRunning(); }

static const JNINativeMethod cognos_methods[] = {
	{"nativeStart", "(Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;)I", (void*)cognos_start},
	{"nativeStop", "()V", (void*)cognos_stop},
	{"nativeRunning", "()I", (void*)cognos_running},
};

JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM* vm, void* reserved) {
	JNIEnv* env;
	if ((*vm)->GetEnv(vm, (void**)&env, JNI_VERSION_1_6) != JNI_OK) return JNI_ERR;
	jclass cls = (*env)->FindClass(env, "com/cognos/data/daemon/NativeDaemon");
	if (cls == NULL) return JNI_ERR;
	if ((*env)->RegisterNatives(env, cls, cognos_methods, 3) != 0) return JNI_ERR;
	return JNI_VERSION_1_6;
}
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
