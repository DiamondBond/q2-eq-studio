// node --test studio/web/tilt.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import eq from './eq.js';
import tl from './tilt.js';

// The ideal curve T(f) in dB of a tilt of s dB/oct, as tilt.js's header gives it.
const sp = (x) => Math.log2(1 + 2 ** (10 * x)) / 10;
const ideal = (s, exclude, f) => (exclude
  ? s * (-sp(Math.log2(183 / f)) + sp(Math.log2(f / 2170)))
  : s * Math.log2(f / 500));

const MODES = [false, true];
const SLOPES = [2, -2, 0.25, -0.25];
const RATES = [44100, 48000, 88200, 96000, 176400, 192000];
const POINTS = Array.from({ length: 300 }, (_, i) => 20 * 800 ** (i / 299)); // 20 Hz to 16 kHz, log-spaced

const tilt = (slope, exclude = false) => ({ slope, exclude });
const left = (bands, f, rate) => eq.response(eq.normalize({ name: '', auto: true, preamp: 0, balance: 0, bands }), f, rate).left;
const near = (actual, want, tol, what) => assert.ok(Math.abs(actual - want) <= tol, `${what}: ${actual.toFixed(3)} dB, want ${want} within ${tol}`);

test('each mode plays its tilt within 0.1 dB to 96 kHz, 0.15 at 176.4 and 192 kHz', () => {
  for (const exclude of MODES) {
    for (const s of SLOPES) {
      for (const rate of RATES) {
        const tol = rate > 96000 ? 0.15 : 0.1;
        const bands = tl.bands(tilt(s, exclude));
        let worst = { f: 0, error: 0 };
        for (const f of POINTS) {
          const error = Math.abs(left(bands, f, rate) - ideal(s, exclude, f));
          if (error > worst.error) worst = { f, error };
        }
        assert.ok(worst.error <= tol, `${exclude ? 'mid' : 'full'} s=${s} at ${rate} Hz: ${worst.f.toFixed(1)} Hz is off by ${worst.error.toFixed(3)} dB, tolerance ${tol}`);
      }
    }
  }
});

test('each set sums to the tilt at 20 Hz and 20 kHz, within 0.2 dB', () => {
  for (const exclude of MODES) {
    const set = tl.SETS[exclude ? 'mid' : 'full'];
    const sum = (type) => set.filter((b) => b.type === type).reduce((total, b) => total + b.c, 0);
    near(sum('LSC'), ideal(1, exclude, 20), 0.2, `${exclude ? 'mid' : 'full'} LSC sum at 20 Hz`);
    near(sum('HSC'), ideal(1, exclude, 20000), 0.2, `${exclude ? 'mid' : 'full'} HSC sum at 20 kHz`);
  }
});

test('at -1.25 dB/oct and 48 kHz, full and exclude read as the curve says', () => {
  const full = tl.bands(tilt(-1.25));
  const mid = tl.bands(tilt(-1.25, true));
  near(left(full, 20, 48000), 5.80, 0.1, 'full at 20 Hz');
  near(left(full, 1000, 48000), -1.25, 0.1, 'full at 1 kHz');
  near(left(full, 20000, 48000), -6.65, 0.1, 'full at 20 kHz');
  near(left(mid, 20, 48000), 3.99, 0.1, 'exclude at 20 Hz');
  near(left(mid, 20000, 48000), -4.0, 0.1, 'exclude at 20 kHz');
  for (const f of [250, 500, 1000, 1600]) near(left(mid, f, 48000), 0, 0.05, `exclude at ${f} Hz`);
});

test('a tilt, serialized and parsed, splits back to the same tilt and bands', () => {
  const user = [
    { on: true, channel: 'all', type: 'PK', freq: 1000, gain: 3, q: 1.41 },
    { on: true, channel: 'L', type: 'PK', freq: 3000, gain: -2, q: 2 },
  ];
  for (const exclude of MODES) {
    for (let i = -200; i <= 200; i += 1) {
      const slope = +(i / 100).toFixed(2);
      const p = { name: 'Tilt', auto: true, preamp: 0, balance: 0, bands: user, tilt: tilt(slope, exclude) };
      const back = eq.parse(eq.serialize(tl.apply(p)));
      assert.equal(back.ok, true, back.error);
      const got = tl.split({ ...eq.normalize(back.preset) });
      // At 0 there are no bands to carry the mode, so exclude comes back false.
      const want = slope ? tl.normalize(p.tilt) : tilt(0);
      assert.deepEqual(got.tilt, want, `slope ${slope}, exclude ${exclude}`);
      assert.deepEqual(got.bands, eq.normalize(p).bands, `slope ${slope}, exclude ${exclude}`);
    }
  }
});

test('one band that matches a single tilt entry is not taken as a tilt', () => {
  const band = { on: true, channel: 'all', type: 'LSC', freq: 160, gain: -3.4, q: 0.44 };
  const got = tl.split({ name: '', auto: true, preamp: 0, balance: 0, bands: [band] });
  assert.deepEqual(got.bands, [band]);
  assert.equal(got.tilt.slope, 0);
});

test('23 bands and a full tilt make 30, and split brings all of them back', () => {
  const user = Array.from({ length: 23 }, (_, i) => ({ on: true, channel: 'all', type: 'PK', freq: 100 + i * 50, gain: 1, q: 1 }));
  const p = { name: '', auto: true, preamp: 0, balance: 0, bands: user, tilt: tilt(-1.25) };
  const applied = tl.apply(p);
  assert.equal(applied.bands.length, 30);
  const back = eq.parse(eq.serialize(applied));
  assert.equal(back.ok, true, back.error);
  const got = tl.split({ ...eq.normalize(back.preset) });
  assert.deepEqual(got.bands, eq.normalize(p).bands);
  assert.deepEqual(got.tilt, tilt(-1.25));
});

test('normalize clamps, rounds and cleans a slope', () => {
  assert.equal(tl.normalize({ slope: 3 }).slope, 2);
  assert.equal(tl.normalize({ slope: -2.004 }).slope, -2);
  assert.equal(tl.normalize({ slope: 'x' }).slope, 0);
  assert.deepEqual(tl.normalize(undefined), { slope: 0, exclude: false });
  assert.ok(Object.is(tl.normalize({ slope: -0.004 }).slope, 0));
});
