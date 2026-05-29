//go:build android

package mobile

/*
#cgo LDFLAGS: -llog
#include <android/log.h>
#include <stdlib.h>
*/
import "C"
import (
	"bufio"
	"io"
	"log"
	"os"
	"syscall"
	"unsafe"
)

const androidLogTag = "GoLog"

func androidLog(line string) {
	ctag := C.CString(androidLogTag)
	cmsg := C.CString(line)
	defer C.free(unsafe.Pointer(ctag))
	defer C.free(unsafe.Pointer(cmsg))
	C.__android_log_write(C.ANDROID_LOG_INFO, ctag, cmsg)
}

type androidWriter struct{}

func (androidWriter) Write(p []byte) (int, error) {
	androidLog(string(p))
	return len(p), nil
}

// redirectLogsToLogcat sends Go log output to Android logcat under the "GoLog" tag.
// Called from Init() on Android builds.
func redirectLogsToLogcat() {
	log.SetOutput(androidWriter{})

	rOut, wOut, _ := os.Pipe()
	os.Stdout = wOut
	syscall.Dup2(int(wOut.Fd()), 1)
	go pipeToLogcat(rOut, "stdout")

	rErr, wErr, _ := os.Pipe()
	os.Stderr = wErr
	syscall.Dup2(int(wErr.Fd()), 2)
	go pipeToLogcat(rErr, "stderr")
}

func pipeToLogcat(r io.Reader, channel string) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), 1024*1024)
	for s.Scan() {
		androidLog(channel + ": " + s.Text())
	}
}
