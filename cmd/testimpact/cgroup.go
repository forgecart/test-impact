// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io/fs"
	"math"
	"path"
	"strconv"
	"strings"
)

// budget is what the machine lets a recording use, as the container the
// recorder runs in sees it: a recording runs as many tests side by side as
// fit into it (pool.go, admit.go).
type budget interface {
	// limits are the processors and the memory the container may use, read
	// anew at each call: a container's limits can be moved while it runs
	// (a pod resized in place), and a recording follows them (refit).
	limits() limits
	// usage is what the container uses now; false where nothing of it can
	// be read (no cgroup v2).
	usage() (usage, bool)
	// heldBy says, for each of the test processes named by their ids, the
	// memory the test's processes hold now, in KiB: the test's own and that
	// of every process it started, however deep (sessions). A test whose
	// processes hold nothing readable is not in the answer.
	heldBy(tests []int) map[int]int64
}

// limits are what a container may use.
type limits struct {
	// Cores are the processors: those the process may run on, or less
	// where a cgroup above it allows less time (cpu.max).
	Cores float64
	// MemoryKiB is the tightest memory limit of the cgroup and of those
	// above it (memory.max, memory.high); zero where none is known, and
	// memory is then not gated.
	MemoryKiB int64
	// GroupKill is set where the kernel's OOM killer takes every process
	// of the cgroup together (memory.oom.group, as the kubelet sets it):
	// no test can then be recorded again after a kill, the job is gone.
	GroupKill bool
	// Source says where the limits were read, for the recording's log.
	Source string
}

// usage is one reading of what a container uses.
type usage struct {
	// Memory says whether FreeKiB was read.
	Memory bool
	// FreeKiB is what is left under the memory limit: the limit less what
	// the kernel cannot give back without swap, at the level where that is
	// least. The page cache is not held: the kernel drops it for free, and
	// a build fills any limit with it. The files that processes have mapped
	// are held, though they are of the cache: the programs' own text, which
	// a process reads back in at once when it is dropped.
	FreeKiB int64
	// CPUMicros is the processor time the cgroup has used so far.
	CPUMicros int64
	// MemStall and CPUStall are the share of the last ten seconds, in
	// percent, in which some task waited for memory or for a processor
	// (the "some avg10" of memory.pressure and cpu.pressure); -1 where the
	// kernel has no such file.
	MemStall, CPUStall float64
	// High counts how often the cgroup was held back at memory.high.
	High int64
	// OOMKills counts the processes of the cgroup the kernel killed for
	// memory.
	OOMKills int64
	// Events says whether High and OOMKills were read whole: a count that
	// could not be read is no count of zero.
	Events bool
}

// kib is the unit the budget counts memory in.
const kib = 1024

// noLimit is the number of bytes from which a memory limit counts as none:
// the kernel writes limits it does not enforce as numbers near the largest.
const noLimit = 1 << 60

// cgroupBudget reads the budget from the cgroup v2 files of the cgroup the
// process runs in. It never reads the machine's own memory (/proc/meminfo):
// in a container that is the node's, not the container's.
type cgroupBudget struct {
	fsys       fs.FS
	processors int
	// own is the directory of the own cgroup; levels are it and every
	// cgroup above it up to the mount, the own one first; none without
	// cgroup v2.
	own    string
	levels []string
	// capped are the levels with a memory limit, each with its limit, as
	// last read.
	capped []memoryLevel
	// cpuLevel is the level whose processor limit is the tightest, the
	// own one where none limits.
	cpuLevel string
	found    limits
	// lastBytes and lastCores are what each limit's file said when it could
	// last be read, by the file: a limit that cannot be read now is the one
	// it was, not one that is gone.
	lastBytes map[string]int64
	lastCores map[string]float64
	// follows says that the process may run on every processor of its
	// cgroup: the processors then are the cgroup's own as they are now
	// (processorsNow).
	follows bool
}

// memoryLevel is a cgroup with a memory limit.
type memoryLevel struct {
	dir      string
	limitKiB int64
}

// newCgroupBudget finds the cgroup this process runs in, in a file system
// rooted at the machine's root, and reads its limits; processors are the
// processors the process may run on. Whatever cannot be read counts as not
// limited, never as a limit of nothing.
func newCgroupBudget(fsys fs.FS, processors int) *cgroupBudget {
	b := &cgroupBudget{fsys: fsys, processors: max(processors, 1), lastBytes: map[string]int64{}, lastCores: map[string]float64{}}
	if own, mount, ok := b.ownCgroup(); ok {
		b.own = own
		for dir := own; ; dir = path.Dir(dir) {
			b.levels = append(b.levels, dir)
			if dir == mount || dir == "." || dir == "/" {
				break
			}
		}
	}
	if own, ok := b.cpuset(); ok {
		b.follows = own == b.processors
	}
	b.read()
	return b
}

// cpuset counts the processors of the process's cgroup: those of the
// nearest level that names its own (cpuset.cpus.effective, which the
// kernel keeps to the processors that are there).
func (b *cgroupBudget) cpuset() (int, bool) {
	for _, dir := range b.levels {
		data, err := fs.ReadFile(b.fsys, path.Join(dir, "cpuset.cpus.effective"))
		if err != nil {
			continue
		}
		return processorsOf(strings.TrimSpace(string(data)))
	}
	return 0, false
}

// processorsOf counts the processors of a list as the kernel writes it:
// numbers and ranges, "0-3,8,10-11".
func processorsOf(list string) (int, bool) {
	count := 0
	for part := range strings.SplitSeq(list, ",") {
		from, to, ranged := strings.Cut(part, "-")
		first, err := strconv.Atoi(from)
		last := first
		if ranged && err == nil {
			last, err = strconv.Atoi(to)
		}
		// No machine has a million processors: a longer range is no list.
		if err != nil || first < 0 || last < first || last-first >= 1<<20 {
			return 0, false
		}
		count += last - first + 1
	}
	return count, count > 0
}

// processorsNow are the processors the process may run on now. The count
// it was started with is the one the process read when it started; where
// the process was not kept to fewer than its cgroup has, the cgroup's own
// are read anew, so that a container that is given more processors while
// the recording runs is seen to have them. Fewer than it started with are
// always taken.
func (b *cgroupBudget) processorsNow() int {
	if own, ok := b.cpuset(); ok && (b.follows || own < b.processors) {
		return own
	}
	return b.processors
}

// limitOf reads the file of a memory limit: the limit in KiB, zero where
// the file says there is none ("max", or a number the kernel does not
// enforce). ok is false where the file cannot be read or holds neither.
func (b *cgroupBudget) limitOf(file string) (limitKiB int64, ok bool) {
	data, err := fs.ReadFile(b.fsys, file)
	if err != nil {
		return 0, false
	}
	text := strings.TrimSpace(string(data))
	if text == "max" {
		return 0, true
	}
	bytes, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, false
	}
	if bytes <= 0 || bytes >= noLimit {
		return 0, true
	}
	return max(bytes/kib, 1), true
}

// read reads the limits of every level as they are now. A limit whose file
// cannot be read now stays what it was when it last could: the admission
// goes by it, and a limit that went unread for a moment would open the
// memory to every waiting test.
func (b *cgroupBudget) read() {
	processors := b.processorsNow()
	b.found = limits{Cores: float64(processors)}
	b.capped = b.capped[:0]
	if len(b.levels) == 0 {
		b.found.Source = fmt.Sprintf("no cgroup v2 limits: %d CPUs, memory not gated", processors)
		return
	}
	b.cpuLevel = b.own
	for _, dir := range b.levels {
		name := path.Join(dir, "cpu.max")
		cores, ok := b.cores(dir)
		if ok {
			b.lastCores[name] = cores
		} else {
			cores = b.lastCores[name]
		}
		if cores > 0 && cores < b.found.Cores {
			b.found.Cores, b.cpuLevel = cores, dir
		}
		limit := int64(0)
		for _, file := range []string{"memory.max", "memory.high"} {
			name := path.Join(dir, file)
			one, ok := b.limitOf(name)
			if ok {
				b.lastBytes[name] = one
			} else {
				one = b.lastBytes[name]
			}
			if one > 0 && (limit == 0 || one < limit) {
				limit = one
			}
		}
		if limit > 0 {
			b.capped = append(b.capped, memoryLevel{dir: dir, limitKiB: limit})
			if b.found.MemoryKiB == 0 || limit < b.found.MemoryKiB {
				b.found.MemoryKiB = limit
			}
		}
	}
	// The kernel kills a cgroup whole where it or a cgroup above it, up to
	// the one whose limit was passed, says so.
	for _, dir := range b.levels {
		if group, ok := b.number(path.Join(dir, "memory.oom.group")); ok && group == 1 && len(b.capped) > 0 {
			b.found.GroupKill = true
		}
		if len(b.capped) > 0 && dir == b.capped[len(b.capped)-1].dir {
			break
		}
	}
	memory := "memory not gated"
	if b.found.MemoryKiB > 0 {
		memory = fmt.Sprintf("%d MiB", b.found.MemoryKiB/kib)
		if b.found.GroupKill {
			memory += ", an OOM kill takes every process"
		}
	}
	b.found.Source = fmt.Sprintf("cgroup v2 /%s: %.2f CPUs, %s", strings.TrimPrefix(b.own, "/"), b.found.Cores, memory)
}

func (b *cgroupBudget) limits() limits {
	b.read()
	return b.found
}

// ownCgroup finds the directory of the cgroup the process runs in and the
// directory cgroup v2 is mounted at, both as paths of the file system.
func (b *cgroupBudget) ownCgroup() (own, mount string, ok bool) {
	data, err := fs.ReadFile(b.fsys, "proc/self/cgroup")
	if err != nil {
		return "", "", false
	}
	// cgroup v2 is the line "0::<path>"; a machine on cgroup v1 has none.
	group := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, found := strings.CutPrefix(line, "0::"); found {
			group, ok = path.Clean("/"+rest), true
		}
	}
	if !ok {
		return "", "", false
	}
	// Where cgroup v2 is mounted, and which cgroup is its root there: in a
	// container with a cgroup namespace of its own the own cgroup is "/"
	// and the mount shows it; without one the mount's root names the
	// cgroup that stands at the mount.
	mount, root := "sys/fs/cgroup", "/"
	if info, err := fs.ReadFile(b.fsys, "proc/self/mountinfo"); err == nil {
		for line := range strings.SplitSeq(string(info), "\n") {
			before, after, found := strings.Cut(line, " - ")
			fields := strings.Fields(before)
			if !found || len(fields) < 5 || !strings.HasPrefix(after, "cgroup2 ") {
				continue
			}
			if within(group, fields[3]) {
				mount, root = strings.Trim(path.Clean(fields[4]), "/"), fields[3]
				break
			}
		}
	}
	if mount == "" {
		mount = "."
	}
	own = path.Join(mount, strings.TrimPrefix(group, strings.TrimSuffix(root, "/")))
	if _, err := fs.Stat(b.fsys, own); err != nil {
		return "", "", false
	}
	return own, mount, true
}

// within reports whether the cgroup lies at or under root.
func within(group, root string) bool {
	root = path.Clean(root)
	return root == "/" || group == root || strings.HasPrefix(group, root+"/")
}

// cores reads the processors a cgroup's cpu.max allows: its quota over its
// period, zero where the file says there is no limit ("max"). ok is false
// where the file cannot be read or holds neither.
func (b *cgroupBudget) cores(dir string) (cores float64, ok bool) {
	data, err := fs.ReadFile(b.fsys, path.Join(dir, "cpu.max"))
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 {
		return 0, false
	}
	period, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || period <= 0 {
		return 0, false
	}
	if fields[0] == "max" {
		return 0, true
	}
	quota, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || quota <= 0 {
		return 0, false
	}
	return float64(quota) / float64(period), true
}

// number reads a file that holds one number.
func (b *cgroupBudget) number(file string) (int64, bool) {
	data, err := fs.ReadFile(b.fsys, file)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return n, err == nil
}

// keyed reads a file of lines "<key> <number>" (memory.stat, memory.events,
// cpu.stat).
func (b *cgroupBudget) keyed(file string) (map[string]int64, bool) {
	data, err := fs.ReadFile(b.fsys, file)
	if err != nil {
		return nil, false
	}
	values := map[string]int64{}
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.ParseInt(value, 10, 64); found && err == nil {
			values[key] = n
		}
	}
	return values, true
}

// stall reads the "some avg10" of a pressure file, -1 where it has none.
func (b *cgroupBudget) stall(file string) float64 {
	data, err := fs.ReadFile(b.fsys, file)
	if err != nil {
		return -1
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		rest, found := strings.CutPrefix(line, "some ")
		if !found {
			continue
		}
		for field := range strings.FieldsSeq(rest) {
			if value, found := strings.CutPrefix(field, "avg10="); found {
				if share, err := strconv.ParseFloat(value, 64); err == nil && share >= 0 && !math.IsNaN(share) && !math.IsInf(share, 0) {
					return share
				}
			}
		}
	}
	return -1
}

// usage reads what the container uses now, against its limits as they are
// now. Where the use of a level with a limit cannot be read, nothing counts
// as free: what is free under that limit is not known, and a reading that
// failed starts no test beside another.
func (b *cgroupBudget) usage() (usage, bool) {
	if len(b.levels) == 0 {
		return usage{}, false
	}
	b.read()
	u := usage{MemStall: -1, CPUStall: -1, Events: true}
	u.Memory = len(b.capped) > 0
	unread := false
	for at, level := range b.capped {
		current, ok := b.number(path.Join(level.dir, "memory.current"))
		stat, ok2 := b.keyed(path.Join(level.dir, "memory.stat"))
		if !ok || !ok2 {
			unread = true
			continue
		}
		held := min(max(current-stat["active_file"]-stat["inactive_file"]+stat["file_mapped"], 0), current) / kib
		if free := level.limitKiB - held; at == 0 || free < u.FreeKiB {
			u.FreeKiB = free
		}
		events, ok := b.keyed(path.Join(level.dir, "memory.events"))
		u.High += events["high"]
		u.Events = u.Events && ok
	}
	if unread {
		u.FreeKiB = 0
	}
	events, ok := b.keyed(path.Join(b.levels[0], "memory.events"))
	u.OOMKills = events["oom_kill"]
	u.Events = u.Events && ok
	if stat, ok := b.keyed(path.Join(b.cpuLevel, "cpu.stat")); ok {
		u.CPUMicros = stat["usage_usec"]
	}
	memoryLevel := b.levels[0]
	if len(b.capped) > 0 {
		memoryLevel = b.capped[0].dir
		for _, level := range b.capped {
			if level.limitKiB == b.found.MemoryKiB {
				memoryLevel = level.dir
				break
			}
		}
	}
	u.MemStall = b.stall(path.Join(memoryLevel, "memory.pressure"))
	u.CPUStall = b.stall(path.Join(b.cpuLevel, "cpu.pressure"))
	return u, true
}

// sessions reads, from the machine's /proc, the processes of each session
// named in wanted: their ids, by the session's id.
//
// The session is how a test's processes are told from all others: a test's
// launcher is started as the leader of a session of its own
// (system.runTest), and every process it starts, however deep and whatever
// process group it makes for itself, stays in that session. Servers a test
// starts (a test API server, say) are such processes: each leads a process
// group of its own, and is reparented when the test's binary is killed, but
// it never leaves the session.
func sessions(fsys fs.FS, wanted map[int]bool) map[int][]int {
	found := map[int][]int{}
	entries, err := fs.ReadDir(fsys, "proc")
	if err != nil {
		return found
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		// A process that ended since it was listed has no file.
		stat, err := fs.ReadFile(fsys, path.Join("proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		if session, ok := sessionOf(string(stat)); ok && wanted[session] {
			found[session] = append(found[session], pid)
		}
	}
	return found
}

// sessionOf reads the session of a process from its /proc/<pid>/stat:
// "<pid> (<name>) <state> <parent> <group> <session> ...". The name may
// hold spaces and brackets, so the fields are counted from its last closing
// bracket.
func sessionOf(stat string) (int, bool) {
	at := strings.LastIndexByte(stat, ')')
	if at < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[at+1:])
	if len(fields) < 4 {
		return 0, false
	}
	session, err := strconv.Atoi(fields[3])
	if err != nil || session <= 0 {
		return 0, false
	}
	return session, true
}

func (b *cgroupBudget) heldBy(tests []int) map[int]int64 {
	wanted := map[int]bool{}
	for _, pid := range tests {
		if pid > 0 {
			wanted[pid] = true
		}
	}
	held := map[int]int64{}
	if len(wanted) == 0 {
		return held
	}
	for session, pids := range sessions(b.fsys, wanted) {
		for _, pid := range pids {
			status, err := fs.ReadFile(b.fsys, path.Join("proc", strconv.Itoa(pid), "status"))
			if err != nil {
				continue
			}
			held[session] += residentKiB(string(status))
		}
	}
	return held
}

// residentKiB reads from a process's /proc/<pid>/status the memory it
// holds that the kernel cannot give back: what it wrote itself and what
// lies in memory-backed files (RssAnon, RssShmem). The program's own text
// is not counted: the container's use counts it once (usage.FreeKiB). A
// kernel that does not tell the two apart gives all of it (VmRSS).
func residentKiB(status string) int64 {
	var apart, all int64
	split := false
	for line := range strings.SplitSeq(status, "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(value), " kB"), 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch key {
		case "RssAnon", "RssShmem":
			apart += n
			split = true
		case "VmRSS":
			all = n
		}
	}
	if split {
		return apart
	}
	return all
}
