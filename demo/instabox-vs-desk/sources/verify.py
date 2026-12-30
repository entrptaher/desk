import cv2,json,statistics,csv,math
from pathlib import Path
import numpy as np
cv2.setNumThreads(2)
rows=[json.load(open(k+'-result.json')) for k in ('instabox2','desk3')]
s=[json.load(open(k+'.json')) for k in ('instabox2','desk3')]
delta=np.array([[e['time']-z['events'][0]['time'] for e in z['events']] for z in s])
print('Schedule variation, ms',abs(delta[0]-delta[1]).max())
assert np.max(abs(delta[0]-delta[1]))<1.1
cap=cv2.VideoCapture('Desk-vs-Instabox.mp4')
assert cap.get(3)==1920 and cap.get(4)==1080 and cap.get(5)==60
with open('Timing.csv','w') as fp:
 out=csv.writer(fp);out.writerow(['action','description','input','instabox_ms','desk_ms','instabox_frame','desk_frame'])
 for i,(a,b) in enumerate(zip(*rows)):
  assert a['id']==b['id'] and a['name']==b['name'] and a['action']==b['action']
  out.writerow([i+1,a['name'],a['action'],a['half_ms'],b['half_ms'],a['frame'],b['frame']])
print('Median original, Desk',*[statistics.median([e['frame']*1000/60-e['input_ms'] for e in r]) for r in rows])
frames=[]
for i in range(1200):
 ok=cap.grab();assert ok
 if 150<=i<960:
  _,f=cap.retrieve()
  frames.append([f[124:904:12,p:p+960:12].astype('float32') for p in (0,960)])
assert not cap.grab()
for n,name in enumerate(('instabox2','desk3')):
 c=cv2.VideoCapture(name+'.mkv'); f0=round((rows[n][0]['input_ms']-750)*.06)
 for _ in range(f0):assert c.grab()
 errors=[]
 for i in range(810):
  ok,f=c.read();assert ok
  errors.append(np.abs(frames[i][n]-f[76:856:12,::12]).mean())
 print(name,'aligned frames',len(errors),'worst mean deviation',round(max(errors),2))
 assert max(errors)<7
