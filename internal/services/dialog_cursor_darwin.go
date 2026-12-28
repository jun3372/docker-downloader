//go:build darwin && cgo && !purego

package services

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

// wailsResetArrowCursor 在原生面板弹出期间将当前光标恢复为系统默认箭头。
// 由于 beginSheetModalForWindow 为非阻塞弹出，这里通过 dispatch_async / dispatch_after
// 投递到主队列，确保在 WebKit 最后一次设置 cursor 之后再执行覆盖。
static void wailsResetArrowCursor(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[[NSCursor arrowCursor] set];
	});
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.08 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
		[[NSCursor arrowCursor] set];
	});
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.25 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
		[[NSCursor arrowCursor] set];
	});
}
*/
import "C"

// resetSystemDialogCursor 修复 WKWebView 打开非阻塞系统面板时光标残留（手型/文本光标）的问题。
func resetSystemDialogCursor() {
	C.wailsResetArrowCursor()
}
