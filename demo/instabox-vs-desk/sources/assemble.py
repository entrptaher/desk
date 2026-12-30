from PIL import Image,ImageFont,ImageDraw
import os,sys,json,cv2,statistics,math,functools
from pathlib import Path
import numpy as np
import subprocess as sp
cv2.setNumThreads(3)
names=['instabox2','desk3']
actions=[('Click','Select Design'),('Enter','Open the folder'),('Ctrl + A','Select all 10 items'),('Ctrl + 2','Show details'),('Ctrl + 1','Show icons'),('Click','Clear selection'),('Click','Select Concept'),('Backspace','Go back'),('Ctrl + A','Select all 16 items'),('Ctrl + 2','Show details'),('Ctrl + 1','Show icons'),('Click','Clear selection')]
bg='#101318'; muted='#a5afbc'; paper='#f8fbff'; orange='#ffbc71'; mint='#69e5c4'
@functools.lru_cache(64)
def font(size,weight):
 f=ImageFont.truetype('/System/Library/Fonts/SFNS.ttf',size)
 f.set_variation_by_axes([100,42,400,weight]);return f
def txt(im,x,y,s,size,color=paper,w=590,anchor='ls'):
 f=font(size,w)
 d=ImageDraw.Draw(im)
 d.text((x,y),s,font=f,anchor=anchor,fill=color)
 return d.textlength(s,font=f)
def line(im,x,y,xx,yy,col,weight=2):
 ImageDraw.Draw(im).line((x,y,xx,yy),fill=col,width=weight)
def fmt(t):return str(math.floor(t+0.5))
class Take:
 def __init__(self,name):
  self.name=name
  self.results=json.load(open(name+'-result.json'))
  self.stamps=[r['input_ms'] for r in self.results]
  self.events=json.load(open(name+'.json'))['events']
  self.cap=cv2.VideoCapture(name+'.mkv')
  self.i=0;self.pic=None
  self.med=statistics.median([r['frame']*1000/60-r['input_ms'] for r in self.results])
 def frame(self,i):
  if i<self.i-1:
   self.cap.set(cv2.CAP_PROP_POS_FRAMES,0)
   self.i=0
  while self.i<=i:
   assert self.cap.grab()
   if self.i==i:
    ok,im=self.cap.retrieve();assert ok
    self.pic=Image.fromarray(cv2.cvtColor(im[76:856],cv2.COLOR_BGR2RGB))
   self.i+=1
  return self.pic.copy()
left,right=map(Take,names)
assert [e['action'] for e in left.events]==[e['action'] for e in right.events]
assert max(abs((s-left.stamps[0])-(t-right.stamps[0])) for s,t in zip(left.stamps,right.stamps))<4
def film(frame,mode):
 im=Image.new('RGB',(1920,1080),bg)
 d=ImageDraw.Draw(im)
 shot=frame/60*1000
 for col,take in enumerate((left,right)):
  x=col*960
  if mode=='hold':pos=take.stamps[2]+150
  elif mode=='summary':pos=take.stamps[8]+150
  else:pos=take.stamps[0]+shot-750
  fi=round(pos*.06)
  n=max([k for k,s in enumerate(take.stamps) if s<=pos+.01]+[-1])
  out=take.frame(fi)
  if n!=-1:
   r=take.results[n];ev=take.events[n]
   done=fi>=r['frame']
   age=pos-r['input_ms']
   if ev['action']=='click' and age<320:
    cx=ev['x']-480;cy=ev['y']-156; rad=22+round(24*min(age/280,1))
    draw=ImageDraw.Draw(out,'RGBA')
    draw.ellipse((cx-rad,cy-rad,cx+rad,cy+rad),outline=(246,98,41,int(240*min(1,(320-age)/150))),width=5)
  im.paste(out,(x,124))
  name='Instabox' if col==0 else 'Desk'
  typ='VNC' if col==0 else 'WebRTC'
  length=txt(im,x+47,82,name,62,paper,680)
  txt(im,x+length+71,81,typ,35,muted,530)
  if mode=='summary':
   val=take.med;color=paper; status='Median'
  elif n==-1:
   val=None;color=muted;status='Ready'
  elif done:
   val=r['half_ms'];color=mint;status='Visible'
  else:
   val=age;color=orange;status='Waiting'
  if val is not None:
   txt(im,x+910,81,fmt(val)+' ms',58,color,675,'rs')
   txt(im,x+637,79,status,34,muted,515,'rs')
  else:txt(im,x+910,78,status,38,color,580,'rs')
  line(im,x,119,x+959,119,'#303641',6)
  if val is not None:line(im,x,119,x+round(min(1,val/600)*957),119,color,6)
 line(im,959,0,959,904,'#414753',2)
 line(im,0,903,1919,903,'#383f49')
 if mode=='hold':
  txt(im,960,975,'150 ms after Ctrl + A',58,paper,670,'ms')
  txt(im,960,1040,'One Linux desktop. One client machine. Watch the files turn blue.',39,muted,510,'ms')
 elif mode=='summary':
  txt(im,960,975,'Median input to visible response',56,paper,670,'ms')
  txt(im,960,1040,'12 actions each   ·   Both viewers connected   ·   60 fps capture',38,muted,520,'ms')
 else:
  if n==-1:
   txt(im,960,1013,'Same 12 actions at normal speed',50,paper,630,'ms')
  else:
   key,word=actions[n]
   w=font(48,640).getlength(key)+62;w2=font(50,605).getlength(word)
   start=round((1920-w-w2-42)/2)
   flash=age<160
   d.rounded_rectangle((start,948,start+w,1034),radius=13,fill=paper if flash else '#29303a',outline='#5d6875',width=2)
   txt(im,start+w/2,989,key,48,bg if flash else paper,640,'mm')
   txt(im,start+w+42,1008,word,50,paper,605)
   txt(im,50,1006,f'{n+1:02} / 12',39,muted,565)
   txt(im,1870,1005,'Real time',37,muted,530,'rs')
 return im
if 'draft' in sys.argv:
 for k,(i,mode) in enumerate([(0,'hold'),(50,'live'),(80,'live'),(188,'live'),(260,'live'),(790,'live'),(0,'summary')]):
  f=film(i,mode);f.resize((960,540),Image.Resampling.LANCZOS).save('check-%d.png'%k)
else:
 enc=sp.Popen(['ffmpeg','-n','-loglevel','error','-f','rawvideo','-s','1920x1080','-framerate','60','-pix_fmt','rgb24','-i','pipe:0','-vf','scale=in_range=pc:out_range=tv:out_color_matrix=bt709,setsar=1','-c:v','libx264','-threads','5','-crf','12','-pix_fmt','yuv420p','-preset','fast','-color_primaries','bt709','-color_trc','bt709','-colorspace','bt709','-movflags','+faststart','Desk-vs-Instabox.mp4'],stdin=sp.PIPE)
 a=film(0,'hold');a.save('Compare.png')
 enc.stdin.write(a.tobytes())
 for i in range(149):enc.stdin.write(a.tobytes())
 for i in range(810):enc.stdin.write(film(i,'live').tobytes())
 end=film(0,'summary')
 for i in range(240):enc.stdin.write(end.tobytes())
 enc.stdin.close();assert enc.wait()==0
