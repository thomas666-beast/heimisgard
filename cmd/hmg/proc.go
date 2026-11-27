package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

func pidPath(in instance) string { return filepath.Join(in.Dir, in.Kind+".pid") }
func logPath(in instance) string { return filepath.Join(in.Dir, in.Kind+".log") }

func readPID(in instance) int {
	b, err := os.ReadFile(pidPath(in))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func isRunning(in instance) bool {
	pid := readPID(in)
	return pid > 0 && pidAlive(pid)
}

func status(in instance) string {
	run, listening := isRunning(in), busy(in.Port)
	switch {
	case run && listening:
		return "running"
	case run:
		return "starting"
	case listening:
		return "port-busy"
	case readPID(in) > 0:
		return "crashed"
	}
	return "stopped"
}

func fmtDur(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func lastLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return nil
	}
	const max = 256 * 1024
	off := int64(0)
	if st.Size() > max {
		off = st.Size() - max
	}
	buf := make([]byte, st.Size()-off)
	f.ReadAt(buf, off)
	lines := strings.Split(strings.TrimRight(string(buf), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

func (a *app) targets(kind string, args []string) ([]instance, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("give a %s name, several names, or 'all'", kind)
	}
	if len(args) == 1 && args[0] == "all" {
		return a.of(kind), nil
	}
	var out []instance
	for _, name := range args {
		i := a.find(kind, name)
		if i < 0 {
			return nil, fmt.Errorf("no %s named %q", kind, name)
		}
		out = append(out, a.reg.Instances[i])
	}
	return out, nil
}

func (a *app) control(kind, verb string, args []string) error {
	if verb == "logs" {
		return a.logs(kind, args)
	}
	ts, err := a.targets(kind, args)
	if err != nil {
		return err
	}
	var first error
	for _, in := range ts {
		var e error
		switch verb {
		case "start":
			e = a.start(in)
		case "stop":
			e = a.stop(in)
		case "restart":
			if e = a.stop(in); e == nil {
				e = a.start(in)
			}
		}
		if e != nil {
			fmt.Fprintf(os.Stderr, "%s %q: %v\n", kind, in.Name, e)
			if first == nil {
				first = e
			}
		}
	}
	return first
}

func (a *app) start(in instance) error {
	if isRunning(in) {
		fmt.Printf("%s %q is already running (pid %d)\n", in.Kind, in.Name, readPID(in))
		return nil
	}
	if busy(in.Port) {
		return fmt.Errorf("port %d is already used by another program (see: hmg status)", in.Port)
	}
	bin, err := binary("heimisgard-" + in.Kind)
	if err != nil {
		return err
	}
	lf, err := os.OpenFile(logPath(in), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	fmt.Fprintf(lf, "\n--- hmg start %s ---\n", time.Now().Format(time.RFC3339))

	cmd := exec.Command(bin)
	cmd.Dir = in.Dir
	cmd.Stdout, cmd.Stderr = lf, lf
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	os.WriteFile(pidPath(in), []byte(strconv.Itoa(pid)), 0o600)
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()

	if in.Kind == "node" {
		for _, r := range a.of("relay") {
			for _, u := range in.Relays {
				if u == relayURL(r.Port) && !busy(r.Port) {
					fmt.Printf("warning: relay %q is not running (hmg relay start %s)\n", r.Name, r.Name)
				}
			}
		}
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			os.Remove(pidPath(in))
			return fmt.Errorf("exited right after start. Last log lines:\n  %s",
				strings.Join(lastLines(logPath(in), 10), "\n  "))
		default:
		}
		if busy(in.Port) {
			fmt.Printf("%s %q started (pid %d)\n", in.Kind, in.Name, pid)
			if in.Kind == "relay" {
				fmt.Printf("  address: %s\n", relayURL(in.Port))
			} else {
				for _, l := range lastLines(logPath(in), 50) {
					if strings.HasPrefix(l, "admin") {
						fmt.Println("  " + l)
					}
				}
			}
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("started (pid %d) but port %d is not open after 8s; check: hmg %s logs %s",
		pid, in.Port, in.Kind, in.Name)
}

func (a *app) stop(in instance) error {
	pid := readPID(in)
	if pid == 0 || !pidAlive(pid) {
		os.Remove(pidPath(in))
		fmt.Printf("%s %q is not running\n", in.Kind, in.Name)
		return nil
	}
	terminate(pid)
	for i := 0; i < 50 && pidAlive(pid); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if pidAlive(pid) {
		forceKill(pid)
		time.Sleep(time.Second)
	}
	os.Remove(pidPath(in))
	fmt.Printf("%s %q stopped\n", in.Kind, in.Name)
	return nil
}

func (a *app) logs(kind string, args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	count := fs.Int("n", 40, "number of lines")
	follow := fs.Bool("f", false, "follow new output")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName(pos, kind)
	if err != nil {
		return err
	}
	i := a.find(kind, name)
	if i < 0 {
		return fmt.Errorf("no %s named %q", kind, name)
	}
	path := logPath(a.reg.Instances[i])
	for _, l := range lastLines(path, *count) {
		fmt.Println(l)
	}
	if !*follow {
		return nil
	}
	var off int64
	if st, err := os.Stat(path); err == nil {
		off = st.Size()
	}
	for {
		time.Sleep(300 * time.Millisecond)
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		if st.Size() < off {
			off = 0
		}
		if st.Size() > off {
			if f, err := os.Open(path); err == nil {
				f.Seek(off, io.SeekStart)
				n, _ := io.Copy(os.Stdout, f)
				off += n
				f.Close()
			}
		}
	}
}

func (a *app) statusAll() error {
	all := append(a.of("relay"), a.of("node")...)
	if len(all) == 0 {
		fmt.Println("nothing created yet. Start with: hmg relay create main")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "KIND\tNAME\tSTATE\tPID\tUPTIME\tADDRESS")
	for _, in := range all {
		st := status(in)
		pid, up := "-", "-"
		if isRunning(in) {
			pid = strconv.Itoa(readPID(in))
			if fi, err := os.Stat(pidPath(in)); err == nil {
				up = fmtDur(time.Since(fi.ModTime()))
			}
		}
		addr := fmt.Sprintf("127.0.0.1:%d", in.Port)
		if in.Kind == "relay" {
			addr = relayURL(in.Port)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", in.Kind, in.Name, st, pid, up, addr)
	}
	return w.Flush()
}

func (a *app) upAll() error {
	var first error
	for _, in := range append(a.of("relay"), a.of("node")...) {
		if err := a.start(in); err != nil {
			fmt.Fprintf(os.Stderr, "%s %q: %v\n", in.Kind, in.Name, err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (a *app) downAll() error {
	for _, in := range append(a.of("node"), a.of("relay")...) {
		if isRunning(in) {
			a.stop(in)
		}
	}
	return nil
}
