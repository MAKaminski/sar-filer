# Walkthrough video

`sar-filer-demo.mp4` is a narrated walkthrough (about 5 minutes, 1080p, English captions in
`demo.srt` and embedded). Everything in it is invented test data and a local FinCEN simulator.

It is generated, not screen-recorded by hand, so it can be rebuilt after UI changes:

| File | Does |
|---|---|
| `narration.json` | The script, one clip per scene (spelled for the voice; captions fix spellings) |
| `cards.html` | Title cards for the intro and outro |
| `tts.py` | Voices each clip locally with [Kokoro-82M](https://huggingface.co/hexgrad/Kokoro-82M) |
| `record.mjs` | Drives the app in headless Chrome with Puppeteer, timed to the clips, saving frames |
| `build.py` | Places each clip at its scene, writes captions, encodes the MP4 with ffmpeg |

```bash
# from sar-filer/, with a fresh stack: docker compose down -v && docker compose up -d
W=$(mktemp -d); mkdir -p $W/wav
uv run --python 3.12 --with kokoro --with soundfile --with 'torch<2.9' python docs/demo/tts.py docs/demo/narration.json $W/wav
for f in $W/wav/*.wav; do printf '"%s":%s\n' $(basename $f .wav) $(ffprobe -v error -show_entries format=duration -of csv=p=0 $f); done | paste -sd, - | sed 's/^/{/;s/$/}/' > $W/durations.json
npm i --prefix $W puppeteer && PUPPETEER=$W/node_modules/puppeteer/lib/puppeteer/puppeteer.js node docs/demo/record.mjs $W $PWD/docs/demo/cards.html
python3 docs/demo/build.py $W docs/demo/narration.json docs/demo/sar-filer-demo.mp4
```
