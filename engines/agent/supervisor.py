"""Own exactly one CLI group; an inherited pipe, not a PID lookup, tracks its parent."""
import os
import select
import signal
import subprocess
import sys
import time

def darwin_group_is_zombie_only(pgid):
    """Check only our unreaped leader's group; uncertainty never means clean."""
    import ctypes
    import errno

    state=os.waitid(os.P_PID,pgid,os.WEXITED|os.WNOHANG|os.WNOWAIT)
    if state is None or state.si_pid!=pgid:return False

    # Public Darwin libproc ABI: sys/proc_info.h proc_bsdshortinfo.
    class Info(ctypes.Structure):
        _fields_=[(name,ctypes.c_uint32) for name in ("pid","ppid","pgid","status")]+[
            ("comm",ctypes.c_char*16)]+[(name,ctypes.c_uint32) for name in (
                "flags","uid","gid","ruid","rgid","svuid","svgid","reserved")]

    try:
        library=ctypes.CDLL("/usr/lib/libproc.dylib",use_errno=True)
        members=library.proc_listpgrppids
        members.argtypes=[ctypes.c_int,ctypes.c_void_p,ctypes.c_int]
        members.restype=ctypes.c_int  # PID count, not byte count.
        info=library.proc_pidinfo
        info.argtypes=[ctypes.c_int,ctypes.c_int,ctypes.c_uint64,ctypes.c_void_p,ctypes.c_int]
        info.restype=ctypes.c_int
        # A bounded exact-group query, never a scan of all machine processes.
        slots=65536
        pids=(ctypes.c_int*slots)()
        ctypes.set_errno(0)
        count=members(pgid,pids,ctypes.sizeof(pids))
        if count<=0 or count>=slots or ctypes.get_errno():return False
        leader_seen=False
        for pid in pids[:count]:
            if pid<=0:return False
            entry=Info()
            ctypes.set_errno(0)
            size=info(pid,13,0,ctypes.byref(entry),ctypes.sizeof(entry))
            if size!=ctypes.sizeof(entry):
                # libproc's short info excludes zombies (ESRCH). The caller
                # has already confirmed our still-unreaped leader with waitid.
                # Other vanished/zombie members cannot keep this group alive.
                if ctypes.get_errno()==errno.ESRCH:
                    leader_seen=leader_seen or pid==pgid
                    continue
                return False
            if entry.pid!=pid:return False
            if entry.pgid!=pgid:
                if pid==pgid:return False
                continue
            if entry.status!=5:return False  # SZOMB, sys/proc.h.
            leader_seen=leader_seen or pid==pgid
        return leader_seen
    except (OSError,AttributeError,ValueError):
        return False

def main():
    parent_fd=int(sys.argv[1])
    command=sys.argv[2:]
    status_fd=None
    if command[:1]==["--status-fd"]:
        status_fd=int(command[1]);command=command[2:]
        if status_fd<3 or status_fd==parent_fd:raise ValueError("invalid status pipe")
    if parent_fd<3 or not command:raise ValueError("invalid supervisor invocation")
    if not all(hasattr(os,name) for name in ("waitid","WNOWAIT","WEXITED","WNOHANG","P_PID")):
        raise ValueError("non-reaping child observation unavailable")
    process=subprocess.Popen(command,start_new_session=True,close_fds=True)
    stopping=False
    def exited():
        if process.returncode is not None:return True
        try:
            value=os.waitid(os.P_PID,process.pid,os.WEXITED|os.WNOHANG|os.WNOWAIT)
            return value is not None and value.si_pid==process.pid
        except ChildProcessError:
            if process.returncode is not None:return True
            raise
    def kill_group(sig):
        # Never signal a recycled PID: until wait(), the direct child remains
        # unreaped, including after its normal exit. Its group is still owned.
        if process.returncode is not None:return
        try:os.killpg(process.pid,sig)
        except ProcessLookupError:pass
        except PermissionError:
            # XNU killpg1 filters unreaped zombies and returns POSIX EPERM
            # when no eligible member remains. Confirm that exact group has
            # no live member before ignoring it. See apple-oss-distributions/xnu,
            # bsd/kern/kern_sig.c (killpg1).
            if sys.platform!="darwin" or not exited() or not darwin_group_is_zombie_only(process.pid):raise
    def stop(_sig=None,_frame=None):
        nonlocal stopping
        if process.returncode is not None or stopping:return
        stopping=True
        try:
            kill_group(signal.SIGKILL if _sig==signal.SIGUSR1 else signal.SIGTERM)
            deadline=time.monotonic()+2
            while not exited() and time.monotonic()<deadline:time.sleep(.01)
            kill_group(signal.SIGKILL)
            process.wait(timeout=1)
        finally:stopping=False
    signal.signal(signal.SIGTERM,stop)
    signal.signal(signal.SIGINT,stop)
    signal.signal(signal.SIGUSR1,stop)
    try:
        while not exited():
            if select.select([parent_fd],[],[],.1)[0] and not os.read(parent_fd,1):
                stop();break
        # The leader may exit while helpers still own stdout or keep running.
        # Kill its remaining group before reaping releases the owned PID.
        kill_group(signal.SIGKILL)
        code=process.wait()
        if status_fd is not None:os.write(status_fd,str(code).encode("ascii"))
        return code
    finally:
        stop();os.close(parent_fd)
        if status_fd is not None:os.close(status_fd)

if __name__=="__main__":
    try:sys.exit(main())
    except Exception:sys.exit(1)
