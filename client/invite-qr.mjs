// Dependency-free QR Model 2 byte encoder, versions 1–10, error correction L.
// All work stays in the browser: no image service, endpoint, or fetched script.
const VERSIONS = [
  [19, 7, 1, []], [34, 10, 1, [6, 18]], [55, 15, 1, [6, 22]],
  [80, 20, 1, [6, 26]], [108, 26, 1, [6, 30]], [136, 18, 2, [6, 34]],
  [156, 20, 2, [6, 22, 38]], [194, 24, 2, [6, 24, 42]],
  [232, 30, 2, [6, 26, 46]], [274, 18, 4, [6, 28, 50]],
];

/** Multiply in QR's GF(256), primitive polynomial x^8+x^4+x^3+x^2+1. */
function multiply(a, b) {
  let result = 0;
  for (; b; b >>>= 1) {
    if (b & 1) result ^= a;
    a = (a << 1) ^ ((a & 128) ? 0x11d : 0);
  }
  return result;
}

/** Reed–Solomon parity for one data block. */
function parity(data, degree) {
  let generator = [1];
  let root = 1;
  for (let i = 0; i < degree; i += 1) {
    const next = Array(generator.length + 1).fill(0);
    generator.forEach((n, j) => { next[j] ^= n; next[j + 1] ^= multiply(n, root); });
    generator = next;
    root = multiply(root, 2);
  }
  const work = [...data, ...Array(degree).fill(0)];
  for (let i = 0; i < data.length; i += 1) {
    const lead = work[i];
    generator.forEach((n, j) => { work[i + j] ^= multiply(n, lead); });
  }
  return work.slice(-degree);
}

/** Encode an exact UTF-8 payload as a square boolean matrix (without quiet zone).
 * @param {string} payload
 * @returns {boolean[][]}
 */
export function qrMatrix(payload) {
  const bytes = new TextEncoder().encode(payload);
  const vi = VERSIONS.findIndex(([capacity], i) => 4 + (i < 9 ? 8 : 16) + bytes.length * 8 <= capacity * 8);
  if (vi < 0) throw new RangeError('QR payload exceeds 271 bytes');
  const version = vi + 1;
  const [capacity, ecc, count, alignment] = VERSIONS[vi];
  const bits = [];
  const append = (n, width) => { for (let i = width - 1; i >= 0; i -= 1) bits.push((n >>> i) & 1); };
  append(4, 4);
  append(bytes.length, version < 10 ? 8 : 16);
  bytes.forEach((b) => append(b, 8));
  append(0, Math.min(4, capacity * 8 - bits.length));
  while (bits.length % 8) bits.push(0);
  const data = [];
  for (let i = 0; i < bits.length; i += 8) data.push(bits.slice(i, i + 8).reduce((n, b) => n * 2 + b, 0));
  for (let pad = 0; data.length < capacity; pad += 1) data.push(pad % 2 ? 0x11 : 0xec);
  const blocks = [];
  let offset = 0;
  for (let i = 0; i < count; i += 1) {
    const length = Math.floor(capacity / count) + (i >= count - capacity % count ? 1 : 0);
    const block = data.slice(offset, offset + length);
    blocks.push({ data: block, ecc: parity(block, ecc) });
    offset += length;
  }
  const stream = [];
  for (let i = 0; i < Math.ceil(capacity / count); i += 1) {
    for (const block of blocks) if (i < block.data.length) stream.push(block.data[i]);
  }
  for (let i = 0; i < ecc; i += 1) for (const block of blocks) stream.push(block.ecc[i]);
  const size = version * 4 + 17;
  const matrix = Array.from({ length: size }, () => Array(size).fill(false));
  const reserved = matrix.map((row) => row.slice());
  const set = (x, y, dark) => {
    if (x >= 0 && y >= 0 && x < size && y < size) { matrix[y][x] = Boolean(dark); reserved[y][x] = true; }
  };
  for (let i = 0; i < size; i += 1) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0); }
  for (const [cx, cy] of [[3, 3], [size - 4, 3], [3, size - 4]]) {
    for (let dy = -4; dy <= 4; dy += 1) for (let dx = -4; dx <= 4; dx += 1) {
      const d = Math.max(Math.abs(dx), Math.abs(dy));
      set(cx + dx, cy + dy, d !== 2 && d !== 4);
    }
  }
  for (const y of alignment) for (const x of alignment) {
    if ((x === 6 && (y === 6 || y === size - 7)) || (y === 6 && x === size - 7)) continue;
    for (let dy = -2; dy <= 2; dy += 1) for (let dx = -2; dx <= 2; dx += 1) {
      set(x + dx, y + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
    }
  }
  // L + mask 0, BCH protected and XOR-masked by 0x5412.
  const format = 0x77c4;
  const bit = (i) => (format >>> i) & 1;
  for (let i = 0; i <= 5; i += 1) set(8, i, bit(i));
  set(8, 7, bit(6)); set(8, 8, bit(7)); set(7, 8, bit(8));
  for (let i = 9; i < 15; i += 1) set(14 - i, 8, bit(i));
  for (let i = 0; i < 8; i += 1) set(size - 1 - i, 8, bit(i));
  for (let i = 8; i < 15; i += 1) set(8, size - 15 + i, bit(i));
  set(8, size - 8, true);
  if (version >= 7) {
    let remainder = version;
    for (let i = 0; i < 12; i += 1) remainder = (remainder << 1) ^ ((remainder >>> 11) * 0x1f25);
    const info = (version << 12) | remainder;
    for (let i = 0; i < 18; i += 1) {
      const a = size - 11 + i % 3;
      const b = Math.floor(i / 3);
      set(a, b, (info >>> i) & 1); set(b, a, (info >>> i) & 1);
    }
  }
  let cursor = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vertical = 0; vertical < size; vertical += 1) {
      const y = ((right + 1) & 2) === 0 ? size - 1 - vertical : vertical;
      for (let j = 0; j < 2; j += 1) {
        const x = right - j;
        if (reserved[y][x]) continue;
        const value = cursor < stream.length * 8 ? (stream[cursor >>> 3] >>> (7 - cursor % 8)) & 1 : 0;
        matrix[y][x] = Boolean(value ^ ((x + y) % 2 === 0 ? 1 : 0));
        cursor += 1;
      }
    }
  }
  return matrix;
}

/** SVG with the required four-module quiet zone; payload never enters markup.
 * @param {string} payload
 * @returns {string}
 */
export function qrSVG(payload) {
  const matrix = qrMatrix(payload);
  const size = matrix.length + 8;
  const path = [];
  matrix.forEach((row, y) => row.forEach((dark, x) => { if (dark) path.push(`M${x + 4},${y + 4}h1v1h-1z`); }));
  return `<svg class="invite-qr" viewBox="0 0 ${size} ${size}" role="img" aria-label="QR" shape-rendering="crispEdges"><path fill="#fff" d="M0,0h${size}v${size}H0z"/><path fill="#000" d="${path.join('')}"/></svg>`;
}
