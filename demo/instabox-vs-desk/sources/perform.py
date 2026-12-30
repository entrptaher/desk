import ctypes as c,time,math,json
x=c.CDLL('libX11.so.6')
xt=c.CDLL('libXtst.so.6')
x.XOpenDisplay.restype=c.c_void_p
d=c.c_void_p(x.XOpenDisplay(None));assert d.value
def emit(*a):
 print(round(time.time_ns()/1e6,3),*a,flush=True)
def key(name):
 ctrl=name.startswith('ctrl+')
 keys=[x.XKeysymToKeycode(d,x.XStringToKeysym(z.encode())) for z in name.split('+')]
 assert all(keys)
 for k in keys:
  xt.XTestFakeKeyEvent(d,k,True,0);x.XFlush(d)
  if len(keys)>1 and k==keys[0]: time.sleep(.026)
 emit(name);time.sleep(.067)
 for k in reversed(keys):xt.XTestFakeKeyEvent(d,k,False,0)
 x.XFlush(d)
def click():
 xt.XTestFakeButtonEvent(d,1,True,0);x.XFlush(d);emit("click")
 time.sleep(.076);xt.XTestFakeButtonEvent(d,1,False,0);x.XFlush(d)
start=time.monotonic()
def at(t):time.sleep(max(0,start+t-time.monotonic()))
px,py=946,656
def move(t0,t1,x1,y1,bend=38):
 global px,py
 for j in range(round((t1-t0)*105)+1):
  z=j/round((t1-t0)*105);at(t0+(t1-t0)*z);u=z*z*(3-2*z)
  xt.XTestFakeMotionEvent(d,0,int(px+(x1-px)*u),int(py+(y1-py)*u+bend*math.sin(z*math.pi)),0);x.XFlush(d)
 px,py=x1,y1
move(.19,.77,1172,331,-53)
at(.84);click()
at(1.88);key('Return')
move(2.15,2.55,1263,680,21)
at(3.04);key('Control_L+a')
at(4.19);key('Control_L+2')
at(5.34);key('Control_L+1')
at(6.37);click()
move(6.65,7.02,908,332,-32)
at(7.15);click()
at(8.22);key('BackSpace')
at(9.55);key('Control_L+a')
at(10.53);key('Control_L+2')
at(11.42);key('Control_L+1')
move(11.71,12.12,1294,710,17)
at(12.27);click()
at(13.14);x.XCloseDisplay(d)
