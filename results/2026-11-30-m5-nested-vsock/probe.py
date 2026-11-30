import os,time
fd=os.open("/dev/null",os.O_WRONLY)
fs={"noop":lambda:None,"getppid":os.getppid,"write":lambda:os.write(fd,b"x")}
for rep in range(2):
  for k,f in fs.items():
    n=0;s=time.perf_counter()
    while time.perf_counter()-s<1:
      for _ in range(50): f()
      n+=50
    print("SB_RESULT rep=%d %s_us=%.2f" % (rep,k,(time.perf_counter()-s)/n*1e6),flush=True)
