// The PIN the proctor can have made for an exam when importing it. Six digits: read out to the class or written on the board, typed
// in the student's login form, and free of the trouble letters would bring (the server compares the PIN exactly, so "ab3k" is not
// "AB3K"). The digits come from the webview's cryptographic random numbers, never Math.random, and each is equally likely: a byte of
// 250 or more is thrown away, since 256 is not a multiple of 10.

export const PIN_LENGTH = 6;

const fill = bytes => globalThis.crypto.getRandomValues(bytes);

// A PIN anyone would try first: one digit repeated (000000), or a straight run up or down (123456, 654321, 890123).
export function weakPin(pin) {
  if (/^(\d)\1*$/.test(pin)) return true;
  const steps = [...pin].slice(1).map((digit, i) => (Number(digit) - Number(pin[i]) + 10) % 10);
  return steps.every(step => step === 1) || steps.every(step => step === 9);
}

// A new random PIN of `length` digits that is not weak. `random` fills a Uint8Array with random bytes (the tests give their own).
export function generatePin({ length = PIN_LENGTH, random = fill } = {}) {
  // A weak PIN comes once in about 33,000 draws, and a byte is thrown away 6 times in 256; a source that keeps giving either is
  // broken, and saying so beats looping forever.
  for (let attempt = 0; attempt < 100; attempt += 1) {
    const digits = [];
    for (let round = 0; round < 100 && digits.length < length; round += 1) {
      for (const byte of random(new Uint8Array(length * 2))) {
        if (byte < 250 && digits.length < length) digits.push(byte % 10);
      }
    }
    const pin = digits.join('');
    if (pin.length === length && !weakPin(pin)) return pin;
  }
  throw new Error('No PIN could be generated: the random numbers are not random.');
}
