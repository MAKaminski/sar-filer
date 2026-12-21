import sys, json, soundfile as sf, numpy as np
from kokoro import KPipeline
p = KPipeline(lang_code='a')
lines = json.load(open(sys.argv[1]))
out = sys.argv[2]
for key, text in lines.items():
    chunks = [a for _,_,a in p(text, voice='af_heart', speed=1.0)]
    audio = np.concatenate(chunks)
    sf.write(f"{out}/{key}.wav", audio, 24000)
    print(key, round(len(audio)/24000,2), flush=True)
