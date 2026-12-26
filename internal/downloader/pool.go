package downloader

import (
	"os"
	"sync"
	"sync/atomic"
)

func userHomeDir() (string, error) {
	return os.UserHomeDir()
}

// Pool 是固定 worker 数量的协程池，支持动态调整大小并统计忙碌 worker 数。
type Pool struct {
	jobs chan func()

	mu      sync.Mutex
	stops   []chan struct{}
	running int

	busy atomic.Int64
}

func NewPool(size int) *Pool {
	if size < 1 {
		size = 1
	}
	p := &Pool{jobs: make(chan func(), 8192)}
	p.SetSize(size)
	return p
}

// SetSize 调整 worker 数量。
func (p *Pool) SetSize(size int) {
	if size < 1 {
		size = 1
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.stops) < size {
		stop := make(chan struct{})
		p.stops = append(p.stops, stop)
		p.running++
		go p.worker(stop)
	}
	for len(p.stops) > size {
		idx := len(p.stops) - 1
		close(p.stops[idx])
		p.stops = p.stops[:idx]
	}
}

// Submit 投递一个任务到协程池（非阻塞投递到缓冲队列，队列满时等待空位）。
func (p *Pool) Submit(fn func()) {
	p.jobs <- fn
}

func (p *Pool) worker(stop <-chan struct{}) {
	for {
		// 优先响应退出信号
		select {
		case <-stop:
			p.decRunning()
			return
		default:
		}
		select {
		case <-stop:
			p.decRunning()
			return
		case job := <-p.jobs:
			if job == nil {
				continue
			}
			p.busy.Add(1)
			job()
			p.busy.Add(-1)
		}
	}
}

func (p *Pool) decRunning() {
	p.mu.Lock()
	p.running--
	p.mu.Unlock()
}

// Size 返回当前配置的 worker 数量。
func (p *Pool) Size() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.stops)
}

// Busy 返回正在执行任务的 worker 数。
func (p *Pool) Busy() int64 {
	return p.busy.Load()
}

// Close 停止所有 worker（队列中尚未执行的 job 由调用方通过 context 自行取消）。
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ch := range p.stops {
		close(ch)
	}
	p.stops = nil
}
