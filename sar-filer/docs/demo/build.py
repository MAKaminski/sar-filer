import json, re, subprocess, sys
D = sys.argv[1]; NARR = sys.argv[2]; OUT = sys.argv[3]
m = json.load(open(f'{D}/marks.json')); fr = json.load(open(f'{D}/frames.json'))
dur = json.load(open(f'{D}/durations.json')); lines = json.load(open(NARR))
total = m['total']; t0 = fr['t0wall']; frames = fr['frames']

# video: concat list with each frame held until the next one
with open(f'{D}/frames.txt', 'w') as f:
    first = frames[0]['ts'] - t0
    f.write(f"file '{D}/{frames[0]['name']}'\nduration {max(first, 0.001):.4f}\n")
    for a, b in zip(frames, frames[1:] + [None]):
        end = (b['ts'] - t0) if b else total
        f.write(f"file '{D}/{a['name']}'\nduration {max(end - (a['ts'] - t0), 0.001):.4f}\n")
    f.write(f"file '{D}/{frames[-1]['name']}'\n")

# voice: each clip placed at its scene's start
ins, fl = [], []
for i, x in enumerate(m['marks']):
    ins += ['-i', f"{D}/wav/{x['key']}.wav"]; ms = int(x['start'] * 1000)
    fl.append(f"[{i}:a]aresample=48000,adelay={ms}|{ms}[a{i}]")
n = len(m['marks'])
fl.append(''.join(f'[a{i}]' for i in range(n)) + f"amix=inputs={n}:normalize=0,apad,atrim=0:{total:.2f},loudnorm=I=-16:TP=-1.5:LRA=11[out]")
subprocess.run(['ffmpeg', '-y', '-v', 'error', *ins, '-filter_complex', ';'.join(fl), '-map', '[out]', '-ac', '2', f'{D}/voice.wav'], check=True)

# captions: narration split into sentences, timed by length
def ts(t):
    return f"{int(t // 3600):02}:{int(t % 3600 // 60):02}:{int(t % 60):02},{int(round((t % 1) * 1000)) % 1000:03}"
fix = [('Fin-Sen', 'FinCEN'), ('B S A I D', 'BSA ID'), ('B S A', 'BSA'), ('A I ', 'AI '), ('X M L', 'XML'), ('Case ten forty-two', 'Case C-1042')]
cues, k = [], 1
for x in m['marks']:
    txt = lines[x['key']]
    for a, b in fix: txt = txt.replace(a, b)
    sents = re.split(r'(?<=[.!?])\s+', txt); tot = sum(len(s) for s in sents); t = x['start']
    for s in sents:
        d = dur[x['key']] * len(s) / tot
        cues.append(f"{k}\n{ts(t)} --> {ts(t + d)}\n{s}\n"); k += 1; t += d
open(f'{D}/demo.srt', 'w').write('\n'.join(cues))

subprocess.run(['ffmpeg', '-y', '-v', 'error', '-f', 'concat', '-safe', '0', '-i', f'{D}/frames.txt', '-i', f'{D}/voice.wav', '-i', f'{D}/demo.srt',
                '-map', '0:v', '-map', '1:a', '-map', '2:s', '-vf', 'fps=30,scale=1920:1080:flags=lanczos,format=yuv420p',
                '-c:v', 'libx264', '-preset', 'medium', '-crf', '20', '-c:a', 'aac', '-b:a', '160k', '-c:s', 'mov_text', '-metadata:s:s:0', 'language=eng',
                '-t', f'{total:.2f}', '-movflags', '+faststart', OUT], check=True)
print('built', OUT, k - 1, 'captions')
