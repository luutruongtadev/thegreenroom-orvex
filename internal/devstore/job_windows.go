//go:build windows

package devstore

import (
	"sync"
	unsafeptr "unsafe"

	"golang.org/x/sys/windows"
)

var hold struct {
	once sync.Once
	err  error
}

// holdChildren puts this process in a job object that ends every process it
// starts once this one ends. Windows stops a program without a signal, as
// Claude Code does with its MCP server, so the database started here would
// otherwise keep running and keep its port. PostgreSQL recovers on its
// next start. Breaking away is not allowed, so pg_ctl leaves the server
// in this job.
func holdChildren() error {
	hold.once.Do(func() {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			hold.err = err
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafeptr.Pointer(&info)), uint32(unsafeptr.Sizeof(info))); err != nil {
			windows.CloseHandle(job)
			hold.err = err
			return
		}
		// The handle stays open for the life of the process on purpose.
		hold.err = windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	})
	return hold.err
}
