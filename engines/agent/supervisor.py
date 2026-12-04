"""Own exactly one CLI group; an inherited pipe, not a PID lookup, tracks its parent."""
import os
import select
import signal
import subprocess
import sys

def main():
    parent_fd=int(sys.argv[1])
    command=sys.argv[2:]
    if parent_fd<3 or not command:raise ValueError("invalid supervisor invocation")
    process=subprocess.Popen(command,start_new_session=True,close_fds=True)
    def stop(_sig=None,_frame=None):
        if process.poll() is not None:return
        try:
            os.killpg(process.pid,signal.SIGTERM)
            process.wait(timeout=2)
        except subprocess.TimeoutExpired:
            os.killpg(process.pid,signal.SIGKILL)
            process.wait(timeout=1)
        except ProcessLookupError:pass
    signal.signal(signal.SIGTERM,stop)
    signal.signal(signal.SIGINT,stop)
    try:
        while process.poll() is None:
            if select.select([parent_fd],[],[],.1)[0] and not os.read(parent_fd,1):
                stop();break
        return process.wait()
    finally:
        stop();os.close(parent_fd)

if __name__=="__main__":
    try:sys.exit(main())
    except Exception:sys.exit(1)
