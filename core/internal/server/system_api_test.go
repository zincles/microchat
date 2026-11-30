package server

import (
	"testing"
	"testing/fstest"
)

func TestServerCPUUsage(t *testing.T) {
	files := fstest.MapFS{
		"proc/stat": {Data: []byte("cpu 10 2 8 80 5 1 1 3 4 1\ncpu0 0\ncpu1 0\nintr 7\n")},
	}
	before := readCPU(files)
	files["proc/stat"].Data = []byte("cpu 15 2 8 93 7 1 1 3 8 2\ncpu0 0\ncpu1 0\nintr 8\n")
	after := readCPU(files)
	if before.cores != 2 || after.cores != 2 {
		t.Fatalf("逻辑 CPU 数：%d → %d，预期为 2", before.cores, after.cores)
	}
	if percent := before.percentUntil(after); percent == nil || *percent != 25 {
		t.Fatalf("CPU 占用应为 25%%，计数：%+v → %+v", before, after)
	}
	if percent := after.percentUntil(before); percent != nil {
		t.Fatalf("计数回退时不应报告 CPU 占用：%v", *percent)
	}
}

func TestServerMemoryScopes(t *testing.T) {
	files := fstest.MapFS{
		"proc/meminfo":                                   {Data: []byte("MemTotal: 16384 kB\nMemFree: 1024 kB\nMemAvailable: 8192 kB\n")},
		"proc/self/cgroup":                               {Data: []byte("0::/service/microchat\n")},
		"sys/fs/cgroup/memory.current":                   {Data: []byte("4194304\n")},
		"sys/fs/cgroup/service/microchat/memory.current": {Data: []byte("2097152\n")},
		"sys/fs/cgroup/service/microchat/memory.stat":    {Data: []byte("anon 524288\nfile 1048576\nactive_file 1048576\n")},
		"sys/fs/cgroup/service/microchat/memory.max":     {Data: []byte("max\n")},
	}
	if mem := readSystemMemory(files); mem == nil || mem.Total != 16<<20 || mem.Available != 8<<20 {
		t.Fatalf("服务器内存应使用 MemAvailable：%+v", mem)
	}
	group := readGroupMemory(files)
	if group == nil || group.Current != 2<<20 || group.File == nil || *group.File != 1<<20 || group.Anonymous == nil || *group.Anonymous != 1<<19 || group.Peak != nil || group.Limit != nil || !group.Unlimited {
		t.Fatalf("应读取进程所属 cgroup 并保留缺失的峰值：%+v", group)
	}
	delete(files, "sys/fs/cgroup/service/microchat/memory.current")
	if group := readGroupMemory(files); group != nil {
		t.Fatalf("所属 cgroup 不可读时不应报告其他组的内存：%+v", group)
	}
}
