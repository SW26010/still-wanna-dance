import { useEffect, useRef, useState } from 'react';
import { Button } from '@fluentui/react-components';
import { PauseFilled, PlayFilled } from '@fluentui/react-icons';

// Ember — 16 bars at 104 BPM. Yield between notes so opening the page and
// turning a page remain responsive while the local stereo loop is synthesized.
function* ember() {
  const { sin: S, exp: E, tanh: H, min: M } = Math,
    N = 1181568,
    L = new Float32Array(N),
    R = L.slice(),
    W = L.slice();
  let i: number;
  // Group equal pitches by instrument so each waveform is rendered only once.
  const notes = new Map<number, { at: number; accent: number; volume: number }[]>();
  for (let b = 0; b < 16; b++)
    for (let j = 0; j < 13; j++) {
      const p = j > 4,
        n = parseInt(
          p
            ? '.fk.m.o..kh..fh.k..f.cf.m.j...f..fk.m.o.p.o.k....fk..mo.m..j...mo..k.fk.m.j.f....ch.j.k..hk......fk.m.o.p.o.k..hf..hj.m.k.......'[
                8 * b + j - 5
              ]
            : '8fkor7fjmr5chkocfkor1dhkr3afkm3afjmadhkp'[Number('0406345601243460'[b]) * 5 + j],
          36
        );
      if (Number.isNaN(n)) continue;
      // Each instrument has its own range of 36 base-36 pitches.
      const key = n + (p ? 72 : j ? 36 : 0);
      const hits = notes.get(key) ?? [];
      hits.push({
        at: b * 73848 + (p ? (j - 5) * 9231 : j * 338),
        accent: p ? 0 : j ? Number((b % 2 ? '1357' : '1347')[j - 1]) * 9231 : 36924,
        volume: p ? 0.191 - 0.013 * (j % 3) : j ? 0.049 : 0.108,
      });
      notes.set(key, hits);
    }
  for (const [key, hits] of notes) {
    const melody = key >= 72,
      bass = key < 36;
    const f = 0.015272 * 2 ** ((key % 36) / 12 + Number(melody));
    for (i = 0; i < 128000; i++) {
      if (i % 32768 === 0) yield i;
      const t = i / 32e3,
        x = i * f,
        a = M(1, 4 - t);
      const sample = melody
        ? a *
          M(1, t * 80) *
          E(-1.76 * t) *
          (S(x + 0.55 * E(-4 * t) * S(2 * x)) + 0.24 * S(x * 2.001) + 0.14 * S(x * 0.5))
        : a * (1 - E(-t * (bass ? 19 : 8))) * E(-t * 0.87) * (S(x) + 0.37 * S(x * 1.001) + 0.25 * S(x * 2));
      const accent = melody
        ? 0
        : bass
          ? 0.103 * a * M(1, t * 64) * E(-4 * t) * S(x)
          : 0.059 * a * M(1, t * 75) * E(-3.5 * t) * S(2 * x + 0.26 * S(4 * x));
      for (const hit of hits) {
        W[(hit.at + i) % N] += sample * hit.volume;
        if (!melody) W[(hit.at + i + hit.accent) % N] += accent;
      }
    }
  }
  for (i = N; i--; ) {
    if (i % 32768 === 0) yield i;
    const d = (n: number) => W[(i + N - n) % N];
    L[i] = H(W[i] + 0.19 * d(13870) + 0.16 * d(851) + 0.08 * d(27772));
    R[i] = H(W[i] + 0.19 * d(18427) + 0.16 * d(1259) + 0.08 * d(36887));
  }
  return [L, R];
}

// Rendering samples needs no playback permission. Start alongside the report
// request and share the same loop with autoplay, manual starts and retries.
async function renderLoop() {
  const score = ember();
  const { scheduler } = window as Window & { scheduler?: { yield?: () => Promise<void> } };
  for (;;) {
    if (scheduler?.yield) await scheduler.yield();
    else await new Promise<void>((done) => setTimeout(done, 0));
    const start = performance.now();
    do {
      const step = score.next();
      if (step.done) {
        const tracks = step.value;
        const buffer = new AudioBuffer({ numberOfChannels: 2, length: tracks[0].length, sampleRate: 32000 });
        tracks.forEach((track, j) => buffer.copyToChannel(track, j));
        return buffer;
      }
    } while (performance.now() - start < 8);
  }
}

let loop: Promise<AudioBuffer> | undefined;
export function prepareMusic() {
  return (loop ??= renderLoop().catch((error) => {
    loop = undefined;
    throw error;
  }));
}

type State = 'paused' | 'loading' | 'playing' | 'retry';

function createPlayer(notify: (next: State) => void) {
  let audio: AudioContext | undefined;
  let source: AudioBufferSourceNode | undefined;
  let gain: GainNode | undefined;
  let building = false,
    paused = false,
    quiet = false;
  const level = () => (quiet ? 0.195 : 0.555);
  const playing = () => !!source && audio?.state === 'running';
  function update() {
    notify(building ? 'loading' : playing() ? 'playing' : 'paused');
  }
  function fade(duration: number, fromSilence = false) {
    if (!audio || !gain) return;
    const t = audio.currentTime,
      volume = gain.gain;
    if (fromSilence) {
      volume.cancelScheduledValues(t);
      volume.setValueAtTime(0, t);
    } else if (volume.cancelAndHoldAtTime) volume.cancelAndHoldAtTime(t);
    else {
      const previous = volume.value;
      volume.cancelScheduledValues(t);
      volume.setValueAtTime(previous, t);
    }
    volume.linearRampToValueAtTime(level(), t + duration);
  }
  function clear() {
    source?.stop();
    const old = audio;
    source = undefined;
    gain = undefined;
    audio = undefined;
    building = false;
    if (old && old.state !== 'closed') void old.close().catch(() => {});
  }
  function failed(c?: AudioContext) {
    if (audio !== c) return;
    clear();
    paused = true;
    notify('retry');
  }
  async function play(c: AudioContext) {
    if (building || source || paused || audio !== c || c.state !== 'running' || document.hidden) return;
    building = true;
    update();
    try {
      const buffer = await prepareMusic();
      if (audio !== c || paused || document.hidden || c.state !== 'running') return;
      source = c.createBufferSource();
      source.buffer = buffer;
      source.loop = true;
      gain = c.createGain();
      source.connect(gain).connect(c.destination);
      fade(2.4, true);
      source.start();
    } catch {
      failed(c);
    } finally {
      if (audio === c) {
        building = false;
        update();
      }
    }
  }
  function start(gesture = false) {
    if (paused || document.hidden) return;
    try {
      if (!audio || audio.state === 'closed') {
        const fresh = new AudioContext();
        audio = fresh;
        fresh.onstatechange = () => {
          if (fresh === audio) {
            void play(fresh);
            update();
          }
        };
      }
      const c = audio;
      if (c.state === 'running') void play(c);
      else if (gesture || source) {
        if (source) fade(1.2, true);
        void c
          .resume()
          .then(() => play(c))
          .catch(() => failed(c));
      }
    } catch {
      failed(audio);
    }
  }
  function user(event: Event) {
    if (!(event.target instanceof Element && event.target.closest('.tone')) && !source) start(true);
  }
  function visible() {
    if (document.hidden) {
      if (audio) void audio.suspend().catch(() => {});
    } else start();
  }
  function hide() {
    clear();
    update();
  }
  document.addEventListener('pointerdown', user);
  document.addEventListener('keydown', user);
  document.addEventListener('visibilitychange', visible);
  window.addEventListener('pagehide', hide);
  window.addEventListener('pageshow', visible);
  start();
  return {
    toggle() {
      if (playing() || building) {
        paused = true;
        if (building) {
          clear();
          update();
        } else if (audio)
          void audio.suspend().catch(() => {
            clear();
            update();
          });
      } else {
        paused = false;
        start(true);
      }
    },
    soften(next: boolean) {
      quiet = next;
      fade(1.3);
    },
    dispose() {
      document.removeEventListener('pointerdown', user);
      document.removeEventListener('keydown', user);
      document.removeEventListener('visibilitychange', visible);
      window.removeEventListener('pagehide', hide);
      window.removeEventListener('pageshow', visible);
      clear();
    },
  };
}

export function MusicButton({ quiet }: { quiet: boolean }) {
  const [state, setState] = useState<State>('paused');
  const player = useRef<ReturnType<typeof createPlayer> | null>(null);
  useEffect(() => {
    const value = createPlayer(setState);
    player.current = value;
    return () => value.dispose();
  }, []);
  useEffect(() => player.current?.soften(quiet), [quiet]);
  const on = state === 'playing',
    loading = state === 'loading';
  return (
    <Button
      appearance="transparent"
      className="tone"
      aria-pressed={on}
      aria-busy={loading}
      aria-label={
        loading
          ? '取消播放配乐'
          : on
            ? '暂停配乐《Ember》'
            : state === 'retry'
              ? '重试播放配乐《Ember》'
              : '播放配乐《Ember》'
      }
      onClick={() => player.current?.toggle()}
    >
      {on || loading ? <PauseFilled aria-hidden="true" /> : <PlayFilled aria-hidden="true" />}
      <span className="beats" aria-hidden="true">
        <i />
        <i />
        <i />
        <i />
        <i />
      </span>
    </Button>
  );
}
