// Pictures the IDE shows that are not text (docs/workspace/student-ide.md, "Pictures"), read from the workspace as bytes, in pieces
// (fs.read_bytes), and made into a data: address by the rules both applications share (shared/theme/picture/bytes.js). The functions here
// take the way to call the workspace, for the tests.

import { isSvgPath, looksLikeSvg, svgDataUri } from '../../../../../shared/theme/picture/picture.js';
import { pictureFromBytes, base64ToBytes, PICTURE_LIMIT } from '../../../../../shared/theme/picture/bytes.js';

const MiB = 1024 * 1024;
// The largest piece of a picture one request brings (agentproto.MaxFileBytes).
export const PIECE = MiB;

// What a picture that could not be read says, from the agent's answer.
export function pictureProblem(reply) {
  switch (reply?.code) {
    case 'NOT_FOUND': return 'the file is not in the workspace';
    case 'TOO_LARGE': return `the file is larger than ${PICTURE_LIMIT / MiB} MiB`;
    case 'BINARY': return 'it is not an SVG picture';
    case 'BAD_PATH': return 'that is not a file';
    // An image built before the agent could send bytes, or bytes in pieces: its agent does not know the request. Its SVG pictures still show.
    case 'BAD_REQUEST': return 'this workspace can show SVG pictures only';
    case 'CONFLICT': case 'CHANGING': return 'the file is being written';
    default: return reply?.message ? String(reply.message) : 'it could not be read';
  }
}

const CHANGED_DURING_READ = Symbol('changed during read');

// Collect one version of the file, or discard the attempt if the pieces no longer agree.
async function readFileAttempt(call, path, limit, onProgress) {
  const pieces = [];
  let got = 0;
  let version = null;
  let size = 0;
  for (;;) {
    const reply = await call('fs.read_bytes', { path, offset: got, length: PIECE });
    if (!reply?.ok) {
      if (reply?.code === 'CONFLICT') return CHANGED_DURING_READ;
      return { code: reply?.code ?? '', problem: pictureProblem(reply), retry: reply?.code === 'UNAVAILABLE' };
    }
    const piece = base64ToBytes(reply.data ?? '');
    if (piece === null) return { code: 'BAD_DATA', problem: 'it could not be read', retry: false };
    const total = reply.size ?? 0;
    if (version === null) {
      version = reply.version ?? '';
      size = total;
      if (size > limit) return { code: 'TOO_LARGE', problem: pictureProblem({ code: 'TOO_LARGE' }), retry: false };
    } else if ((reply.version ?? '') !== version || total !== size) {
      return CHANGED_DURING_READ;
    }
    if (piece.length === 0) {
      if (got < size) return CHANGED_DURING_READ;
      break;
    }
    pieces.push(piece);
    got += piece.length;
    onProgress(got, size);
    if (got >= size) break;
  }
  const bytes = new Uint8Array(got);
  let at = 0;
  for (const piece of pieces) { bytes.set(piece, at); at += piece.length; }
  return { bytes, size, version };
}

// Reads a file of at most `limit` bytes from the workspace, in pieces of PIECE bytes: { bytes, size, version }, or { code, problem, retry }
// (retry: the workspace is starting, or not connected, and asking again later is right). `call(type, fields)` is the model's. Every piece
// says the file's version; one that differs from the first piece's (the file changed between two of them) starts the read again, and a
// file that keeps changing is CHANGING: it is read again after its next change. `onProgress(got, size)` follows the pieces in each attempt.
export async function readFileBytes(call, path, { limit = PICTURE_LIMIT, onProgress = () => {}, tries = 3 } = {}) {
  try {
    for (let attempt = 0; attempt < tries; attempt += 1) {
      const result = await readFileAttempt(call, path, limit, onProgress);
      if (result !== CHANGED_DURING_READ) return result;
    }
    return { code: 'CHANGING', problem: pictureProblem({ code: 'CHANGING' }), retry: false };
  } catch {
    return { code: 'OFFLINE', problem: 'the workspace is not connected', retry: true };
  }
}

// A picture of a Markdown document, read from the workspace: { src } or { problem, retry }. An SVG is read as text (fs.read), which every
// agent knows; the others as bytes.
export async function readPicture(call, path) {
  if (isSvgPath(path)) {
    try {
      const reply = await call('fs.read', { path });
      if (!reply.ok) return { problem: pictureProblem(reply), retry: reply.code === 'UNAVAILABLE' };
      return looksLikeSvg(reply.content) ? { src: svgDataUri(reply.content) } : { problem: 'it is not an SVG picture' };
    } catch {
      return { problem: 'the workspace is not connected', retry: true };
    }
  }
  const read = await readFileBytes(call, path);
  if (!read.bytes) return { problem: read.problem, retry: read.retry };
  return pictureFromBytes(read.bytes);
}
