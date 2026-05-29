//go:build android

package mobile

/*
#cgo LDFLAGS: -llog
#include <android/log.h>
#include <stdlib.h>
*/
import "C"
import (
	"log"
	"unsafe"
)

const androidLogTag = "GoLog"

type androidLogWriter struct{}

func (androidLogWriter) Write(p []byte) (int, error) {
	ctag := C.CString(androidLogTag)
	cmsg := C.CString(string(p))
	defer C.free(unsafe.Pointer(ctag))
	defer C.free(unsafe.Pointer(cmsg))
	C.__android_log_write(C.ANDROID_LOG_INFO, ctag, cmsg)
	return len(p), nil
}

// redirectLogsToLogcat routes Go's log package output to Android logcat
// under the "GoLog" tag.
func redirectLogsToLogcat() {
	log.SetOutput(androidLogWriter{})
}
