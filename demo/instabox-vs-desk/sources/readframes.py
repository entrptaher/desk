import json,numpy as np,re,cv2,math,statistics,sys
from pathlib import Path
cv2.setNumThreads(2)
names=['Select Design','Open Design','Select all','List view','Icon view','Clear selection','Select Concept','Go back','Select all','List view','Icon view','Clear selection']
def extract(k):
 meta=json.load(open(k+'.json'))
 t0=float(re.search(r'start: ([0-9.]+)',open(k+'.log').read()).group(1))*1000
 times=[(e['time']-t0)*.06 for e in meta['events']]
 assert len(times)==12
 cap=cv2.VideoCapture(k+'.mkv');assert cap.get(5)==60
 results=[];cursor=0
 for i,(ev,t) in enumerate(zip(meta['events'],times)):
  before=int(t)-5
  while cursor<before:assert cap.grab();cursor+=1
  raw=[]
  until=math.ceil(t+38)
  while cursor<=until:
   ok,f=cap.read();assert ok
   raw.append(f[217:790:2,222:912:2].copy())
   cursor+=1
  # Region restricted to file content. Use only substantially changed pixels
  # and exclude every mouse location (including the cursor shadow).
  a,b=np.array(raw[0],np.int16),np.array(raw[-1],np.int16)
  mask=np.max(np.abs(b-a),2)>60
  for x,y in [(692,251),(428,252),(783,600),(814,630),(466,576)]:
   mask[max(0,(y-10-217)//2):max(0,(y+29-217)//2),max(0,(x-12-222)//2):max(0,(x+27-222)//2)]=False
  assert mask.sum()>100,(k,i,mask.sum())
  # Pixel becomes evidence only if it approximates its stable final color.
  expect=b[mask]; ys=[]
  for j,f in enumerate(raw):
   v=float(np.mean(np.max(np.abs(f[mask]-expect),1)<42))
   ys.append(v)
  def first(p):
   index=next(j for j in range(len(ys)-1) if min(ys[j:j+2])>=p)
   return before+index
  f10,f50,f90=map(first,[.1,.5,.9]);ms=lambda j:round((j-t)*1000/60)
  assert ms(f10)>0
  result={'id':i+1,'name':names[i],'action':ev['action'],'input_ms':round(t*1000/60,2),'frame':f50,'half_ms':ms(f50),'early_ms':ms(f10),'late_ms':ms(f90)}
  results.append(result)
  print(k,i+1,names[i],round(t,1),f50,ms(f10),ms(f50),ms(f90),int(mask.sum()))
 print('medians:',[statistics.median(r[key] for r in results) for key in ['early_ms','half_ms','late_ms']])
 Path(k+'-result.json').write_text(json.dumps(results,indent=2)+'\n')
if __name__=='__main__':
 for k in sys.argv[1:]:extract(k)
