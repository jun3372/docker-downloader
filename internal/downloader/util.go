package downloader

import "runtime"

func osPlatformOS() string   { return runtime.GOOS }
func osPlatformArch() string { return runtime.GOARCH }
