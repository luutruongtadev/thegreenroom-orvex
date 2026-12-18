//go:build windows

package devkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	unsafeptr "unsafe"

	"golang.org/x/sys/windows"
)

// shellCommand runs a flow's run or until line. Flows are written for a
// POSIX shell, and Claude Code on Windows comes with Git for Windows, so its
// bash runs them when it is found; otherwise cmd.exe does. ORVEX_SHELL
// names another shell that takes the line after -c, or cmd for cmd.exe.
func shellCommand(command string) *exec.Cmd {
	if sh := Shell(); sh != "" {
		return exec.Command(sh, "-c", command)
	}
	cmd := exec.Command("cmd.exe")
	// cmd.exe parses its own command line: pass the line as written.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + command + `"`}
	return cmd
}

// ShellName describes the shell that runs run and until lines.
func ShellName() string {
	if sh := Shell(); sh != "" {
		return sh + " -c"
	}
	return "cmd.exe /c (Git for Windows not found: flows written for sh may fail; set ORVEX_SHELL)"
}

// Shell is the bash used for run and until lines, or "" for cmd.exe.
func Shell() string {
	if strings.EqualFold(os.Getenv("ORVEX_SHELL"), "cmd") {
		return ""
	}
	for _, sh := range []string{os.Getenv("ORVEX_SHELL"), os.Getenv("CLAUDE_CODE_GIT_BASH_PATH")} {
		if sh != "" {
			return sh
		}
	}
	if git, err := exec.LookPath("git"); err == nil {
		// Git for Windows keeps bash in bin next to cmd\git.exe.
		bash := filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe")
		if _, err := os.Stat(bash); err == nil {
			return bash
		}
	}
	for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432"), os.Getenv("LOCALAPPDATA") + `\Programs`} {
		if dir == "" {
			continue
		}
		bash := filepath.Join(dir, "Git", "bin", "bash.exe")
		if _, err := os.Stat(bash); err == nil {
			return bash
		}
	}
	return ""
}

// group holds a command and everything it starts in a job object, so that
// a timeout stops them all.
type group struct{ job windows.Handle }

func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

func attach(cmd *exec.Cmd) (*group, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	// Closing the job ends what is still in it.
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafeptr.Pointer(&info)), uint32(unsafeptr.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	defer windows.CloseHandle(p)
	if err := windows.AssignProcessToJobObject(job, p); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	return &group{job: job}, nil
}

// stop ends the job. Windows has no polite stop for a console tree that
// works without a shared console, so both calls terminate it.
func (g *group) stop(bool) { windows.TerminateJobObject(g.job, 1) }

func (g *group) close() { windows.CloseHandle(g.job) }
