//go:build darwin && (purego || !cgo)

package services

import (
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// purego（CGO_ENABLED=0）构建下通过 libobjc 直接发送 Objective-C 消息重置光标，
// 避免使用 import "C"（CGO 关闭时 cgo 文件会被 Go 工具链忽略）。
var (
	cursorPuregoOnce sync.Once

	cfRunLoopGetMain      func() uintptr
	cfRunLoopPerformBlock func(loop, mode uintptr, block objc.Block)
	cfRunLoopWakeUp       func(loop uintptr)
	cfRunLoopCommonModes  uintptr

	selArrowCursor objc.SEL
	selSet         objc.SEL
)

func initCursorPurego() {
	// 确保 AppKit 已被加载，NSCursor 类才会注册到 Objective-C runtime。
	if _, err := purego.Dlopen(
		"/System/Library/Frameworks/AppKit.framework/AppKit",
		purego.RTLD_NOW|purego.RTLD_GLOBAL,
	); err != nil {
		return
	}
	lib, err := purego.Dlopen(
		"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
		purego.RTLD_NOW|purego.RTLD_GLOBAL,
	)
	if err != nil {
		return
	}
	modes, err := purego.Dlsym(lib, "kCFRunLoopCommonModes")
	if err != nil || modes == 0 {
		return
	}
	purego.RegisterLibFunc(&cfRunLoopGetMain, lib, "CFRunLoopGetMain")
	purego.RegisterLibFunc(&cfRunLoopPerformBlock, lib, "CFRunLoopPerformBlock")
	purego.RegisterLibFunc(&cfRunLoopWakeUp, lib, "CFRunLoopWakeUp")

	cfRunLoopCommonModes = **(**uintptr)(unsafe.Pointer(&modes))
	selArrowCursor = objc.RegisterName("arrowCursor")
	selSet = objc.RegisterName("set")
}

// scheduleArrowCursorOnMain 将光标重置调度到主 RunLoop 的 common modes，
// 使其在系统文件对话框的模态嵌套 RunLoop 中也能立即执行（dispatch_async 会被模态阻塞）。
func scheduleArrowCursorOnMain() {
	if cfRunLoopPerformBlock == nil || cfRunLoopGetMain == nil || cfRunLoopWakeUp == nil {
		return
	}
	block := objc.NewBlock(func(_ objc.Block) {
		cls := objc.GetClass("NSCursor")
		if cls == 0 {
			return
		}
		arrow := objc.ID(cls).Send(selArrowCursor)
		if arrow != 0 {
			arrow.Send(selSet)
		}
	})
	loop := cfRunLoopGetMain()
	if loop != 0 {
		cfRunLoopPerformBlock(loop, cfRunLoopCommonModes, block)
		cfRunLoopWakeUp(loop)
	}
	block.Release()
}

// resetSystemDialogCursor 修复 WKWebView 打开系统面板时光标残留的问题。
func resetSystemDialogCursor() {
	cursorPuregoOnce.Do(initCursorPurego)
	scheduleArrowCursorOnMain()
	go func() {
		time.Sleep(80 * time.Millisecond)
		scheduleArrowCursorOnMain()
		time.Sleep(170 * time.Millisecond)
		scheduleArrowCursorOnMain()
	}()
}
