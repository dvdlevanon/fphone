#!/bin/sh
# Blind set: same front-camera scene through stock libcamera tuning, our tuning (3 EVs), and the
# raw recipe #42. Runs from the PC: tools/blind-generic.sh <phone ip>. Keep the scene still (~45 s).
# Output: play/cam/compare/generic/<random>.jpg; key in $KEY (default: scratch file outside the repo).
set -e
ip=${1:?phone ip}
here=$(cd "$(dirname "$0")/.." && pwd)
out=$here/compare/generic
work=$(mktemp -d)
KEY=${KEY:-$work/key.txt}
ssh -o BatchMode=yes user@$ip 'set -e; rm -rf /tmp/blind; mkdir -p /tmp/blind/raw; cd /tmp/blind
export LIBCAMERA_LOG_LEVELS=*:ERROR
cap(){ (sleep 4; echo s; sleep 2) | env $1 timeout 8 ~/lcgrab 1 320 240 $2 2>$3.log >$3.bin; }
T=LIBCAMERA_IPA_CONFIG_PATH=/home/user/tuning
cap X=1 0 stock-ev0; cap X=1 1 stock-ev1; cap $T 0 ours-ev0; cap $T 0.5 ours-ev05; cap $T 1 ours-ev1
l=$(grep "exp " ours-ev0.log | tail -1); e=$(echo "$l" | awk "{print \$3}"); g=$(echo "$l" | awk "{print \$6}")
eu=$(awk "BEGIN{printf \"%d\", $e*1000}")
~/rawgrab 1 /tmp/blind/raw 1 $eu:$g >/dev/null 2>&1
~/develop raw/*.raw $e $g recipe.ppm grey >/dev/null 2>&1
echo "recipe exposure $e ms gain $g"'
scp -q "user@$ip:/tmp/blind/*.bin" "user@$ip:/tmp/blind/recipe.ppm" "$work/"
rm -rf "$out"; mkdir -p "$out"
python3 - "$work" "$out" "$KEY" <<'PY'
import struct,subprocess,random,sys
work,out,key=sys.argv[1:]
names=['stock-ev0','stock-ev1','ours-ev0','ours-ev05','ours-ev1']
for n in names:
    d=open(f'{work}/{n}.bin','rb').read(); o=0
    while o+24<=len(d):
        m,w,h,st=struct.unpack_from('<4I',d,o); o+=24
        if m==0x4f464e49: continue
        sz=st*h*3//2
        if m==0x4c495453:
            open(f'{work}/{n}.nv12','wb').write(d[o:o+sz])
            subprocess.run(['ffmpeg','-loglevel','error','-y','-f','rawvideo','-pix_fmt','nv12','-s',f'{st}x{h}','-i',f'{work}/{n}.nv12','-vf',f'crop={w}:{h}:0:0,scale=in_range=full:out_range=full,scale=1600:1200:flags=area','-q:v','2',f'{work}/{n}.jpg'],check=True)
            break
        o+=sz
    else: sys.exit(f'{n}: no still')
subprocess.run(['ffmpeg','-loglevel','error','-y','-i',f'{work}/recipe.ppm','-vf','scale=1600:1200:flags=area','-q:v','2',f'{work}/recipe.jpg'],check=True)
names.append('recipe')
nums=random.sample(range(10,99),len(names))
for n,k in zip(names,nums): subprocess.run(['cp',f'{work}/{n}.jpg',f'{out}/{k}.jpg'],check=True)
open(key,'w').write('\n'.join(sorted(f'{k} {n}' for n,k in zip(names,nums)))+'\n')
PY
echo "done: $(ls "$out" | tr '\n' ' ')"
