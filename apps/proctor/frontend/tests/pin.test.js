import test from 'node:test';
import assert from 'node:assert/strict';
import { generatePin, weakPin, PIN_LENGTH } from '../src/pin.js';

// A source that hands out the given bytes in order, again and again.
const bytesOf = values => {
  let next = 0;
  return array => { for (let i = 0; i < array.length; i += 1) array[i] = values[next++ % values.length]; return array; };
};

test('a generated PIN is six digits from the cryptographic random numbers', () => {
  assert.equal(PIN_LENGTH, 6);
  const seen = new Set();
  for (let i = 0; i < 200; i += 1) {
    const pin = generatePin();
    assert.match(pin, /^[0-9]{6}$/);
    assert.equal(weakPin(pin), false);
    seen.add(pin);
  }
  assert.ok(seen.size > 190, 'PINs repeat far more than chance allows');
});

test('the digits are the bytes modulo 10, and a byte of 250 or more is thrown away', () => {
  assert.equal(generatePin({ random: bytesOf([3, 250, 17, 255, 42, 9, 101, 64]) }), '372914');
  assert.equal(generatePin({ length: 4, random: bytesOf([249, 251, 0, 128]) }), '9089');
});

test('every digit is equally likely', () => {
  const counts = Array(10).fill(0);
  for (let i = 0; i < 10000; i += 1) for (const digit of generatePin()) counts[Number(digit)] += 1;
  // Chi-squared with 9 degrees of freedom: 40 is far past p = 0.0001, so only a real bias fails it.
  const expected = 60000 / 10;
  const chi = counts.reduce((sum, count) => sum + (count - expected) ** 2 / expected, 0);
  assert.ok(chi < 40, `digit counts ${counts.join(', ')} (chi-squared ${chi.toFixed(1)})`);
});

test('weak PINs are never handed out', () => {
  for (const pin of ['000000', '777777', '123456', '654321', '890123', '210987', '012345']) assert.equal(weakPin(pin), true, pin);
  for (const pin of ['372914', '102938', '112233', '135791']) assert.equal(weakPin(pin), false, pin);
  // A source whose first draw makes 111111 and whose second makes 372914 hands out the second (each draw takes twelve bytes).
  assert.equal(generatePin({ random: bytesOf([1, 1, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 3, 7, 2, 9, 1, 4, 0, 0, 0, 0, 0, 0]) }), '372914');
});

test('a source that is not random is an error, not an endless loop', () => {
  assert.throws(() => generatePin({ random: bytesOf([0]) }), /not random/);
  assert.throws(() => generatePin({ random: bytesOf([255]) }), /not random/);
});
