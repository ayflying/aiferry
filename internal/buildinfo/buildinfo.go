package buildinfo

import (
	"os"
	"strings"
	"sync"
)

var (
	Version  = "dev"
	Revision = "unknown"

	versionFilePath = "/app/VERSION"

	runtimeVersionOnce sync.Once
	cachedVersion      string
)

// RuntimeVersion 返回运行镜像打包的版本号，首次读取后在进程内缓存，避免热路径重复读盘。
func RuntimeVersion() string {
	runtimeVersionOnce.Do(func() {
		cachedVersion = resolveRuntimeVersion()
	})
	return cachedVersion
}

func resolveRuntimeVersion() string {
	contents, err := os.ReadFile(versionFilePath)
	if err != nil {
		return Version
	}
	if version := strings.TrimSpace(string(contents)); version != "" {
		return version
	}
	return Version
}
