// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
	"testing/fstest"
)

// machine is a file system as a process sees its machine: the files of
// /proc and of the cgroup mount a test names, by their path without the
// leading slash.
func machine(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

// cgroupMount is the line of /proc/self/mountinfo of cgroup v2 mounted at
// /sys/fs/cgroup with the cgroup root at its root.
const cgroupMount = "30 23 0:26 %s /sys/fs/cgroup rw,nosuid,nodev,noexec,relatime shared:4 - cgroup2 cgroup2 rw,nsdelegate,memory_recursiveprot\n"

func mountedAt(root string) string { return strings.Replace(cgroupMount, "%s", root, 1) }

// A pod's limit stands on the pod's cgroup while the container's own says
// "max": the budget is the tightest limit of the cgroup and of every one
// above it.
func TestTheBudgetIsTheTightestLimitOnTheWayUpToTheMount(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":                            "0::/kubepods/pod1/c1\n",
		"proc/self/mountinfo":                         "22 1 0:21 / /proc rw - proc proc rw\n" + mountedAt("/"),
		"sys/fs/cgroup/kubepods/pod1/c1/cpu.max":      "max 100000\n",
		"sys/fs/cgroup/kubepods/pod1/c1/memory.max":   "max\n",
		"sys/fs/cgroup/kubepods/pod1/c1/memory.high":  "max\n",
		"sys/fs/cgroup/kubepods/pod1/cpu.max":         "200000 100000\n",
		"sys/fs/cgroup/kubepods/pod1/memory.max":      "4294967296\n",
		"sys/fs/cgroup/kubepods/cpu.max":              "max 100000\n",
		"sys/fs/cgroup/kubepods/memory.max":           "8589934592\n",
		"sys/fs/cgroup/kubepods/pod1/c1/cgroup.procs": "1\n",
	}), 8)
	got := b.limits()
	if got.Cores != 2 || got.MemoryKiB != 4194304 || got.GroupKill {
		t.Errorf("limits = %.2f CPUs, %d KiB, group kill %v; want 2.00 CPUs, 4194304 KiB, no group kill", got.Cores, got.MemoryKiB, got.GroupKill)
	}
	if want := "cgroup v2 /sys/fs/cgroup/kubepods/pod1/c1: 2.00 CPUs, 4096 MiB"; got.Source != want {
		t.Errorf("source = %q, want %q", got.Source, want)
	}
}

// In a container with a cgroup namespace of its own the process is in "/",
// and the mount shows the container's cgroup: its files are the limits.
func TestACgroupNamespacesRootIsTheContainersOwnCgroup(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":               "0::/\n",
		"proc/self/mountinfo":            mountedAt("/"),
		"sys/fs/cgroup/cpu.max":          "400000 100000\n",
		"sys/fs/cgroup/memory.max":       "4294967296\n",
		"sys/fs/cgroup/memory.oom.group": "1\n",
	}), 56)
	got := b.limits()
	if got.Cores != 4 || got.MemoryKiB != 4194304 || !got.GroupKill {
		t.Errorf("limits = %.2f CPUs, %d KiB, group kill %v; want 4.00 CPUs, 4194304 KiB and the group kill the kubelet sets", got.Cores, got.MemoryKiB, got.GroupKill)
	}
	if want := "cgroup v2 /sys/fs/cgroup: 4.00 CPUs, 4096 MiB, an OOM kill takes every process"; got.Source != want {
		t.Errorf("source = %q, want %q", got.Source, want)
	}
}

// Without a cgroup namespace the mount's root names the cgroup that stands
// at the mount: the process's path is read from there.
func TestAMountOfACgroupBelowTheRootIsReadFromItsRoot(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":            "0::/kubepods/pod1/c1/inner\n",
		"proc/self/mountinfo":         mountedAt("/kubepods/pod1/c1"),
		"sys/fs/cgroup/cpu.max":       "150000 100000\n",
		"sys/fs/cgroup/inner/cpu.max": "max 100000\n",
	}), 4)
	if got := b.limits(); got.Cores != 1.5 || got.MemoryKiB != 0 {
		t.Errorf("limits = %.2f CPUs, %d KiB; want 1.50 CPUs of the mount's cgroup and no memory limit", got.Cores, got.MemoryKiB)
	}
}

// memory.high holds a cgroup back before memory.max kills in it: the lower
// of the two is the limit.
func TestMemoryHighBelowMemoryMaxIsTheLimit(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":          "0::/\n",
		"proc/self/mountinfo":       mountedAt("/"),
		"sys/fs/cgroup/memory.max":  "4294967296\n",
		"sys/fs/cgroup/memory.high": "3221225472\n",
	}), 4)
	if got := b.limits(); got.MemoryKiB != 3145728 || got.Cores != 4 {
		t.Errorf("limits = %.2f CPUs, %d KiB; want 4.00 CPUs (no cpu.max) and 3145728 KiB, memory.high", got.Cores, got.MemoryKiB)
	}
}

// The processors a process may run on bound the cores where a cgroup
// allows more time than they give.
func TestTheProcessorsBoundTheCores(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":      "0::/\n",
		"proc/self/mountinfo":   mountedAt("/"),
		"sys/fs/cgroup/cpu.max": "800000 100000\n",
	}), 2)
	if got := b.limits(); got.Cores != 2 {
		t.Errorf("cores = %.2f, want 2.00: the two processors the process may run on", got.Cores)
	}
}

// Without cgroup v2 the budget is the processors, memory is not gated, and
// nothing of the use can be read.
func TestWithoutCgroupV2TheBudgetIsTheProcessorsAndMemoryIsNotGated(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]string{
		"cgroup v1":            {"proc/self/cgroup": "12:memory:/docker/abc\n11:cpu,cpuacct:/docker/abc\n"},
		"no proc":              {},
		"a cgroup not mounted": {"proc/self/cgroup": "0::/system.slice/x.service\n", "proc/self/mountinfo": "22 1 0:21 / /proc rw - proc proc rw\n"},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newCgroupBudget(machine(files), 56)
			got := b.limits()
			if got.Cores != 56 || got.MemoryKiB != 0 || got.GroupKill {
				t.Errorf("limits = %.2f CPUs, %d KiB, group kill %v; want 56.00 CPUs and no memory limit", got.Cores, got.MemoryKiB, got.GroupKill)
			}
			if want := "no cgroup v2 limits: 56 CPUs, memory not gated"; got.Source != want {
				t.Errorf("source = %q, want %q", got.Source, want)
			}
			if u, ok := b.usage(); ok {
				t.Errorf("usage = %+v, want none readable", u)
			}
		})
	}
}

// A limit that cannot be read is no limit: never a limit of no processor or
// of no memory, which would stop the recording.
func TestAnUnreadableLimitCountsAsNoneNeverAsZero(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ cpu, memory string }{
		"garbage":           {"lots\n", "plenty\n"},
		"nothing":           {"", ""},
		"zero":              {"0 100000\n", "0\n"},
		"negative":          {"-1 100000\n", "-4096\n"},
		"no period":         {"400000 0\n", "max\n"},
		"one field":         {"400000\n", "max\n"},
		"overflow":          {"99999999999999999999 100000\n", "99999999999999999999\n"},
		"the kernel's most": {"max 100000\n", "9223372036854771712\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newCgroupBudget(machine(map[string]string{
				"proc/self/cgroup":         "0::/\n",
				"proc/self/mountinfo":      mountedAt("/"),
				"sys/fs/cgroup/cpu.max":    c.cpu,
				"sys/fs/cgroup/memory.max": c.memory,
			}), 3)
			if got := b.limits(); got.Cores != 3 || got.MemoryKiB != 0 {
				t.Errorf("limits = %.2f CPUs, %d KiB; want 3.00 CPUs and no memory limit", got.Cores, got.MemoryKiB)
			}
		})
	}
}

// What is free under the limit leaves the page cache out, both of its
// lists, and keeps what lies in memory for good, a file system in memory
// among it, and the files that processes have mapped: their own text.
func TestWhatIsFreeLeavesThePageCacheOut(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":             "0::/\n",
		"proc/self/mountinfo":          mountedAt("/"),
		"sys/fs/cgroup/cpu.max":        "400000 100000\n",
		"sys/fs/cgroup/memory.max":     "4294967296\n",
		"sys/fs/cgroup/memory.current": "4194304000\n",
		"sys/fs/cgroup/memory.stat":    "anon 1073741824\nfile 3120562176\nshmem 104857600\nfile_mapped 104857600\nfile_dirty 52428800\ninactive_file 2147483648\nactive_file 868220928\n",
		"sys/fs/cgroup/memory.events":  "low 0\nhigh 7\nmax 4211\noom 1\noom_kill 2\noom_group_kill 0\n",
		"sys/fs/cgroup/cpu.stat":       "usage_usec 123456789\nuser_usec 100000000\nsystem_usec 23456789\nnr_throttled 12\n",
		"sys/fs/cgroup/memory.pressure": "some avg10=1.50 avg60=0.40 avg300=0.10 total=123456\n" +
			"full avg10=0.75 avg60=0.20 avg300=0.05 total=65432\n",
		"sys/fs/cgroup/cpu.pressure": "some avg10=62.25 avg60=30.00 avg300=10.00 total=987654\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n",
	}), 56)
	got, ok := b.usage()
	if !ok {
		t.Fatal("usage: nothing readable, want a reading")
	}
	// 4194304000 - 2147483648 - 868220928 + 104857600 (the mapped files)
	// = 1283457024 bytes held = 1253376 KiB; 4194304 KiB - 1253376 KiB =
	// 2940928 KiB free. Pages waiting to be written are not held.
	want := usage{Memory: true, FreeKiB: 2940928, CPUMicros: 123456789, MemStall: 1.5, CPUStall: 62.25, High: 7, OOMKills: 2, Events: true}
	if got != want {
		t.Errorf("usage = %+v, want %+v", got, want)
	}
}

// With limits on two levels, what is free is the least of the two: the
// pod's cgroup also holds what the container's neighbours hold.
func TestWhatIsFreeIsTheLeastOfTheLimitedLevels(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":                    "0::/pod/c1\n",
		"proc/self/mountinfo":                 mountedAt("/"),
		"sys/fs/cgroup/pod/c1/memory.max":     "4294967296\n",
		"sys/fs/cgroup/pod/c1/memory.current": "1073741824\n",
		"sys/fs/cgroup/pod/c1/memory.stat":    "inactive_file 0\nactive_file 0\n",
		"sys/fs/cgroup/pod/c1/memory.events":  "high 0\noom_kill 0\n",
		"sys/fs/cgroup/pod/memory.max":        "5368709120\n",
		"sys/fs/cgroup/pod/memory.current":    "4294967296\n",
		"sys/fs/cgroup/pod/memory.stat":       "inactive_file 0\nactive_file 0\n",
	}), 4)
	got, ok := b.usage()
	// The container: 4194304 - 1048576 = 3145728 KiB free; the pod:
	// 5242880 - 4194304 = 1048576 KiB free.
	if !ok || !got.Memory || got.FreeKiB != 1048576 {
		t.Errorf("usage = %+v (%v), want 1048576 KiB free: what the pod's limit leaves", got, ok)
	}
	if got.MemStall != -1 || got.CPUStall != -1 {
		t.Errorf("stall = %v and %v, want -1 for both: the kernel has no pressure files here", got.MemStall, got.CPUStall)
	}
}

// A pressure file that does not read as one counts as none.
func TestAPressureFileThatCannotBeReadCountsAsNone(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"empty":               "",
		"no some":             "full avg10=3.00 avg60=0.00 avg300=0.00 total=0\n",
		"no avg10":            "some avg60=3.00 avg300=0.00 total=0\n",
		"not a share":         "some avg10=much avg60=0.00 avg300=0.00 total=0\n",
		"negative":            "some avg10=-3.00 avg60=0.00 avg300=0.00 total=0\n",
		"not a number at all": "some avg10=NaN avg60=0.00 avg300=0.00 total=0\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newCgroupBudget(machine(map[string]string{
				"proc/self/cgroup":              "0::/\n",
				"proc/self/mountinfo":           mountedAt("/"),
				"sys/fs/cgroup/memory.max":      "4294967296\n",
				"sys/fs/cgroup/memory.current":  "0\n",
				"sys/fs/cgroup/memory.stat":     "",
				"sys/fs/cgroup/memory.pressure": body,
				"sys/fs/cgroup/cpu.pressure":    body,
			}), 4)
			got, ok := b.usage()
			if !ok || got.MemStall != -1 || got.CPUStall != -1 {
				t.Errorf("usage = %+v (%v), want a reading with both stalls -1", got, ok)
			}
		})
	}
}

// A memory limit whose use cannot be read leaves nothing free: a reading
// that failed starts no test beside another. That holds for one level that
// cannot be read beside one that can: what the level above the container
// has left is not what the container has left.
func TestAMemoryUseThatCannotBeReadLeavesNothingFree(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":         "0::/\n",
		"proc/self/mountinfo":      mountedAt("/"),
		"sys/fs/cgroup/memory.max": "4294967296\n",
	}), 4)
	got, ok := b.usage()
	if !ok || !got.Memory || got.FreeKiB != 0 {
		t.Errorf("usage = %+v (%v), want a reading of memory with 0 KiB free", got, ok)
	}
	two := newCgroupBudget(machine(map[string]string{
		"proc/self/cgroup":                    "0::/pod/c1\n",
		"proc/self/mountinfo":                 mountedAt("/"),
		"sys/fs/cgroup/pod/c1/memory.max":     "4294967296\n",
		"sys/fs/cgroup/pod/c1/memory.current": "1073741824\n",
		"sys/fs/cgroup/pod/c1/memory.stat":    "inactive_file 0\nactive_file 0\n",
		// The pod's use cannot be read: no memory.current.
		"sys/fs/cgroup/pod/memory.max":  "2147483648\n",
		"sys/fs/cgroup/pod/memory.stat": "inactive_file 0\nactive_file 0\n",
	}), 4)
	got, ok = two.usage()
	// The container alone would leave 4194304 - 1048576 = 3145728 KiB,
	// more than the pod's whole limit of 2097152 KiB.
	if !ok || !got.Memory || got.FreeKiB != 0 {
		t.Errorf("usage = %+v (%v), want 0 KiB free: the pod's use, under the tighter limit, cannot be read", got, ok)
	}
	if got.Events {
		t.Errorf("usage says its counts were read, want not: no level has a memory.events")
	}
}

// A limit whose file cannot be read for a moment is still the limit: the
// budget goes by what the file last said, and by what it says once it can
// be read again, "max" for none among it.
func TestALimitThatCannotBeReadStaysWhatItWas(t *testing.T) {
	t.Parallel()
	fsys := machine(map[string]string{
		"proc/self/cgroup":             "0::/\n",
		"proc/self/mountinfo":          mountedAt("/"),
		"sys/fs/cgroup/cpu.max":        "400000 100000\n",
		"sys/fs/cgroup/memory.max":     "4294967296\n",
		"sys/fs/cgroup/memory.high":    "max\n",
		"sys/fs/cgroup/memory.current": "1073741824\n",
		"sys/fs/cgroup/memory.stat":    "inactive_file 0\nactive_file 0\n",
	})
	b := newCgroupBudget(fsys, 56)
	if got := b.limits(); got.Cores != 4 || got.MemoryKiB != 4194304 {
		t.Fatalf("at the start the limits = %v CPUs and %d KiB, want 4 and 4194304", got.Cores, got.MemoryKiB)
	}
	// Neither limit can be read.
	delete(fsys, "sys/fs/cgroup/cpu.max")
	delete(fsys, "sys/fs/cgroup/memory.max")
	if got := b.limits(); got.Cores != 4 || got.MemoryKiB != 4194304 {
		t.Errorf("with the limits' files gone the limits = %v CPUs and %d KiB, want 4 and 4194304 as last read", got.Cores, got.MemoryKiB)
	}
	if got, ok := b.usage(); !ok || !got.Memory || got.FreeKiB != 3145728 {
		t.Errorf("with the limit's file gone the reading = %+v (%v), want memory gated with 3145728 KiB free", got, ok)
	}
	// What they hold cannot be read as a limit.
	fsys["sys/fs/cgroup/cpu.max"] = &fstest.MapFile{Data: []byte("\n")}
	fsys["sys/fs/cgroup/memory.max"] = &fstest.MapFile{Data: []byte("plenty\n")}
	if got := b.limits(); got.Cores != 4 || got.MemoryKiB != 4194304 {
		t.Errorf("with limits that are no numbers the limits = %v CPUs and %d KiB, want 4 and 4194304 as last read", got.Cores, got.MemoryKiB)
	}
	// They can be read again, and have moved.
	fsys["sys/fs/cgroup/cpu.max"] = &fstest.MapFile{Data: []byte("200000 100000\n")}
	fsys["sys/fs/cgroup/memory.max"] = &fstest.MapFile{Data: []byte("2147483648\n")}
	if got := b.limits(); got.Cores != 2 || got.MemoryKiB != 2097152 {
		t.Errorf("read again the limits = %v CPUs and %d KiB, want 2 and 2097152", got.Cores, got.MemoryKiB)
	}
	// Taken off, which a file that says so is, and one that cannot be read
	// is not.
	fsys["sys/fs/cgroup/cpu.max"] = &fstest.MapFile{Data: []byte("max 100000\n")}
	fsys["sys/fs/cgroup/memory.max"] = &fstest.MapFile{Data: []byte("max\n")}
	if got := b.limits(); got.Cores != 56 || got.MemoryKiB != 0 {
		t.Errorf("taken off the limits = %v CPUs and %d KiB, want the 56 processors and no memory limit", got.Cores, got.MemoryKiB)
	}
}

// The counts of a container's memory events are read whole or said not to
// be: a file that is missing at one level is no count of zero.
func TestCountsOfMemoryEventsAreReadWholeOrNotAtAll(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"proc/self/cgroup":                    "0::/pod/c1\n",
		"proc/self/mountinfo":                 mountedAt("/"),
		"sys/fs/cgroup/pod/c1/memory.max":     "4294967296\n",
		"sys/fs/cgroup/pod/c1/memory.current": "1073741824\n",
		"sys/fs/cgroup/pod/c1/memory.stat":    "inactive_file 0\nactive_file 0\n",
		"sys/fs/cgroup/pod/c1/memory.events":  "high 3\noom_kill 2\n",
		"sys/fs/cgroup/pod/memory.max":        "8589934592\n",
		"sys/fs/cgroup/pod/memory.current":    "2147483648\n",
		"sys/fs/cgroup/pod/memory.stat":       "inactive_file 0\nactive_file 0\n",
		"sys/fs/cgroup/pod/memory.events":     "high 4\noom_kill 9\n",
	}
	fsys := machine(files)
	b := newCgroupBudget(fsys, 4)
	// The kills are the container's own, the times held back those of both.
	if got, ok := b.usage(); !ok || !got.Events || got.OOMKills != 2 || got.High != 7 {
		t.Errorf("usage = %+v (%v), want its counts read: 2 kills, held back 7 times", got, ok)
	}
	delete(fsys, "sys/fs/cgroup/pod/memory.events")
	if got, ok := b.usage(); !ok || got.Events {
		t.Errorf("without the pod's memory.events usage = %+v (%v), want its counts said not to be read", got, ok)
	}
	fsys["sys/fs/cgroup/pod/memory.events"] = &fstest.MapFile{Data: []byte(files["sys/fs/cgroup/pod/memory.events"])}
	delete(fsys, "sys/fs/cgroup/pod/c1/memory.events")
	if got, ok := b.usage(); !ok || got.Events {
		t.Errorf("without the container's memory.events usage = %+v (%v), want its counts said not to be read", got, ok)
	}
}

// A container that is given more processors while the recording runs has
// them: where the process may run on every processor of its cgroup, the
// cgroup's own are read anew. A process that was kept to fewer when it
// started stays with those, and fewer are always taken.
func TestTheProcessorsFollowTheCgroupsOwnWhileItRuns(t *testing.T) {
	t.Parallel()
	files := func() fstest.MapFS {
		return machine(map[string]string{
			"proc/self/cgroup":    "0::/pod/c1\n",
			"proc/self/mountinfo": mountedAt("/"),
			// The container's cgroup names no processors of its own: the
			// pod's are its.
			"sys/fs/cgroup/pod/c1/cpu.max":            "max 100000\n",
			"sys/fs/cgroup/pod/cpuset.cpus.effective": "0-3\n",
			"sys/fs/cgroup/cpuset.cpus.effective":     "0-55\n",
		})
	}
	fsys := files()
	b := newCgroupBudget(fsys, 4)
	if got := b.limits().Cores; got != 4 {
		t.Fatalf("at the start the processors = %v, want 4", got)
	}
	fsys["sys/fs/cgroup/pod/cpuset.cpus.effective"] = &fstest.MapFile{Data: []byte("0-3,8,10-12\n")}
	if got := b.limits().Cores; got != 8 {
		t.Errorf("with the cgroup given 0-3,8,10-12 the processors = %v, want 8", got)
	}
	fsys["sys/fs/cgroup/pod/cpuset.cpus.effective"] = &fstest.MapFile{Data: []byte("5\n")}
	if got := b.limits().Cores; got != 1 {
		t.Errorf("with the cgroup left one processor the processors = %v, want 1", got)
	}
	// A list that is none: the processors the process started with.
	for _, list := range []string{"", "\n", "a-b\n", "3-1\n", "0-99999999\n", "-1\n", "0,,1\n"} {
		fsys["sys/fs/cgroup/pod/cpuset.cpus.effective"] = &fstest.MapFile{Data: []byte(list)}
		if got := b.limits().Cores; got != 4 {
			t.Errorf("with the cgroup's processors written %q the processors = %v, want the 4 it started with", list, got)
		}
	}
	// Kept to two of its cgroup's four when it started.
	fsys = files()
	pinned := newCgroupBudget(fsys, 2)
	fsys["sys/fs/cgroup/pod/cpuset.cpus.effective"] = &fstest.MapFile{Data: []byte("0-7\n")}
	if got := pinned.limits().Cores; got != 2 {
		t.Errorf("a process kept to 2 processors in a cgroup grown to 8 has %v, want 2", got)
	}
	fsys["sys/fs/cgroup/pod/cpuset.cpus.effective"] = &fstest.MapFile{Data: []byte("0\n")}
	if got := pinned.limits().Cores; got != 1 {
		t.Errorf("a process kept to 2 processors in a cgroup left 1 has %v, want 1", got)
	}
}

// A container's limits can be moved while it runs: the budget reads them
// anew each time, and what is free is counted against the limit as it is
// at the reading.
func TestTheBudgetFollowsLimitsThatMoveWhileItRuns(t *testing.T) {
	t.Parallel()
	fsys := machine(map[string]string{
		"proc/self/cgroup":             "0::/\n",
		"proc/self/mountinfo":          mountedAt("/"),
		"sys/fs/cgroup/cpu.max":        "400000 100000\n",
		"sys/fs/cgroup/memory.max":     "4294967296\n",
		"sys/fs/cgroup/memory.current": "1073741824\n",
		"sys/fs/cgroup/memory.stat":    "inactive_file 0\nactive_file 0\n",
	})
	b := newCgroupBudget(fsys, 56)
	if got := b.limits(); got.Cores != 4 || got.MemoryKiB != 4194304 {
		t.Fatalf("at the start the limits = %v CPUs and %d KiB, want 4 and 4194304", got.Cores, got.MemoryKiB)
	}
	if got, ok := b.usage(); !ok || got.FreeKiB != 3145728 {
		t.Fatalf("at the start %d KiB are free (%v), want 3145728", got.FreeKiB, ok)
	}
	// The pod is resized: eight processors, eight gibibytes.
	fsys["sys/fs/cgroup/cpu.max"] = &fstest.MapFile{Data: []byte("800000 100000\n")}
	fsys["sys/fs/cgroup/memory.max"] = &fstest.MapFile{Data: []byte("8589934592\n")}
	if got, ok := b.usage(); !ok || got.FreeKiB != 7340032 {
		t.Errorf("after the limit was raised %d KiB are free (%v), want 7340032: 8388608 less the 1048576 held", got.FreeKiB, ok)
	}
	if got := b.limits(); got.Cores != 8 || got.MemoryKiB != 8388608 || got.Source != "cgroup v2 /sys/fs/cgroup: 8.00 CPUs, 8192 MiB" {
		t.Errorf("after the resize the limits = %v CPUs, %d KiB (%s), want 8, 8388608 and the line that says so", got.Cores, got.MemoryKiB, got.Source)
	}
	// And down: two gibibytes, less than a moment ago was free.
	fsys["sys/fs/cgroup/memory.max"] = &fstest.MapFile{Data: []byte("2147483648\n")}
	if got, ok := b.usage(); !ok || got.FreeKiB != 1048576 {
		t.Errorf("after the limit was lowered %d KiB are free (%v), want 1048576: 2097152 less the 1048576 held", got.FreeKiB, ok)
	}
	// The limit is taken off: memory is no longer gated.
	fsys["sys/fs/cgroup/memory.max"] = &fstest.MapFile{Data: []byte("max\n")}
	if got, ok := b.usage(); !ok || got.Memory {
		t.Errorf("without a limit the reading = %+v (%v), want one that holds no memory", got, ok)
	}
	if got := b.limits(); got.MemoryKiB != 0 {
		t.Errorf("without a limit the memory limit = %d KiB, want 0", got.MemoryKiB)
	}
}

// A test's processes are those of the session its binary leads: the
// Kubernetes test servers a test starts lead process groups of their own,
// and are handed to another parent when the binary is killed, but they stay
// in the session. What they hold together is the test's memory: what each
// wrote itself and what lies in memory-backed files, without the programs'
// own text.
func TestTheMemoryOfATestIsThatOfEveryProcessOfItsSession(t *testing.T) {
	t.Parallel()
	b := newCgroupBudget(machine(map[string]string{
		// The test binary, leader of session 100.
		"proc/100/stat":   "100 (boot.test) S 50 100 100 0 -1 4194304 1 0\n",
		"proc/100/status": "Name:\tboot.test\nVmHWM:\t  999999 kB\nVmRSS:\t  204800 kB\nRssAnon:\t  150000 kB\nRssFile:\t   50000 kB\nRssShmem:\t    4800 kB\n",
		// A server it started: a group of its own, reparented to process 1,
		// a name with a bracket and a space in it.
		"proc/200/stat":   "200 (kube) apiserver) S 1 200 100 0 -1 4194304 1 0\n",
		"proc/200/status": "Name:\tkube) apiserver\nVmRSS:\t  307200 kB\nRssAnon:\t  300000 kB\nRssFile:\t    7200 kB\nRssShmem:\t       0 kB\n",
		// A process of an older kernel, which does not tell the kinds apart.
		"proc/300/stat":   "300 (etcd) S 100 300 100 0 -1 4194304 1 0\n",
		"proc/300/status": "Name:\tetcd\nVmRSS:\t    1024 kB\n",
		// Another test's session, and a process of no test.
		"proc/400/stat":   "400 (boot.test) S 50 400 400 0 -1 4194304 1 0\n",
		"proc/400/status": "Name:\tboot.test\nRssAnon:\t   77000 kB\nRssShmem:\t       0 kB\n",
		"proc/500/stat":   "500 (postgres) S 1 500 500 0 -1 4194304 1 0\n",
		"proc/500/status": "Name:\tpostgres\nRssAnon:\t 9999999 kB\n",
		// What is no process, and a process that ended while it was read.
		"proc/self/cgroup": "0::/\n",
		"proc/600/stat":    "600 cut short",
		"proc/meminfo":     "MemTotal: 1 kB\n",
	}), 4)
	got := b.heldBy([]int{100, 400, 700, 0})
	// 150000 + 4800, 300000 + 0, 1024; and 77000.
	if len(got) != 2 || got[100] != 455824 || got[400] != 77000 {
		t.Errorf("heldBy = %v, want 455824 KiB for the test of session 100 and 77000 KiB for that of session 400, and no other", got)
	}
	if got := b.heldBy(nil); len(got) != 0 {
		t.Errorf("heldBy of no test = %v, want nothing", got)
	}
}

// The processes of a session are found whatever their names hold.
func TestTheSessionOfAProcessIsReadPastItsName(t *testing.T) {
	t.Parallel()
	for stat, want := range map[string]int{
		"100 (boot.test) S 50 100 100 0 -1": 100,
		"200 (a) b (c) d) R 1 200 77 0 -1":  77,
		"300 () S 1 300 5 0":                5,
		"400 (x) S 1 400":                   0,
		"500 (x) S 1 500 many 0":            0,
		"no brackets at all":                0,
		"":                                  0,
		"600 (x) S 1 600 0 0":               0,
		"700 (x) S 1 700 -3 0":              0,
	} {
		if got, _ := sessionOf(stat); got != want {
			t.Errorf("sessionOf(%q) = %d, want %d", stat, got, want)
		}
	}
	fsys := machine(map[string]string{
		"proc/10/stat": "10 (a) S 1 10 10 0",
		"proc/11/stat": "11 (b) S 10 11 10 0",
		"proc/12/stat": "12 (c) S 1 12 12 0",
	})
	got := sessions(fsys, map[int]bool{10: true})
	if len(got) != 1 || len(got[10]) != 2 || got[10][0]+got[10][1] != 21 {
		t.Errorf("sessions = %v, want the processes 10 and 11 of session 10 alone", got)
	}
}
