package downloader

import (
	"context"
	"io"
	"sync/atomic"
	"time"
)

// stallWatchdog 监控一次下载尝试：超过 timeout 未收到任何数据字节（或响应头迟迟不返回）
// 时触发 cancelAttempt，中断当前镜像源连接，让调用方立即切换下一个镜像源继续断点下载。
type stallWatchdog struct {
	lastActivity atomic.Int64 // UnixNano，最近收到字节或开始等待的时间
	timedOut     atomic.Bool
	stopCh       chan struct{}
	doneCh       chan struct{}
}

func newStallWatchdog(timeout time.Duration, cancelAttempt context.CancelFunc) *stallWatchdog {
	w := &stallWatchdog{
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	w.lastActivity.Store(time.Now().UnixNano())
	interval := min(timeout/4, time.Second)
	if interval < 20*time.Millisecond {
		interval = 20 * time.Millisecond
	}
	go func() {
		defer close(w.doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-w.stopCh:
				return
			case now := <-ticker.C:
				if now.Sub(time.Unix(0, w.lastActivity.Load())) >= timeout {
					w.timedOut.Store(true)
					cancelAttempt()
					return
				}
			}
		}
	}()
	return w
}

// Stop 停止看门狗并等待其退出（每次创建的看门狗只调用一次）。
func (w *stallWatchdog) Stop() {
	close(w.stopCh)
	<-w.doneCh
}

// activityReader 在每次读到数据时刷新活跃时间；同时隐藏底层 Reader 的 WriteTo 方法，
// 确保 io.Copy 始终经过该包装器统计字节。
type activityReader struct {
	r io.Reader
	w *stallWatchdog
}

func (ar *activityReader) Read(p []byte) (int, error) {
	n, err := ar.r.Read(p)
	if n > 0 {
		ar.w.lastActivity.Store(time.Now().UnixNano())
	}
	return n, err
}
