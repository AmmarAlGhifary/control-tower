// Package proc reads the process table: parent links, command names and arguments.
package proc

// Proc is one process.
type Proc struct {
	PID  int
	PPID int
	Comm string // executable name, possibly truncated by the kernel
}

// Table is a snapshot of all processes visible to this user.
type Table struct {
	procs    map[int]Proc
	children map[int][]int
}

// Snapshot reads the current process table.
func Snapshot() (*Table, error) {
	list, err := list()
	if err != nil {
		return nil, err
	}
	return NewTable(list), nil
}

// NewTable builds a table from a list of processes (also used by tests).
func NewTable(list []Proc) *Table {
	t := &Table{procs: make(map[int]Proc, len(list)), children: map[int][]int{}}
	for _, p := range list {
		t.procs[p.PID] = p
		if p.PPID != p.PID {
			t.children[p.PPID] = append(t.children[p.PPID], p.PID)
		}
	}
	return t
}

// Get returns a process by pid.
func (t *Table) Get(pid int) (Proc, bool) {
	p, ok := t.procs[pid]
	return p, ok
}

// Ancestors returns pid followed by its parent, grandparent and so on up to the root.
func (t *Table) Ancestors(pid int) []int {
	var chain []int
	seen := map[int]bool{}
	for pid > 0 && !seen[pid] {
		seen[pid] = true
		chain = append(chain, pid)
		p, ok := t.procs[pid]
		if !ok {
			break
		}
		pid = p.PPID
	}
	return chain
}

// Descendants returns root and every process below it, breadth first.
func (t *Table) Descendants(root int) []Proc {
	var out []Proc
	queue := []int{root}
	seen := map[int]bool{}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		if p, ok := t.procs[pid]; ok {
			out = append(out, p)
		}
		queue = append(queue, t.children[pid]...)
	}
	return out
}

// Args returns a process's argument vector, or nil if it cannot be read.
func Args(pid int) []string {
	return args(pid)
}
