// Saves a fetched response as a file download without keeping it around: the body becomes a
// Blob, the Blob an object URL for one programmatic click, and the URL is revoked at once.
// Nothing is written to web storage and no reference to the data stays in this module.

import { filenameFromDisposition } from './files.js';

/** Downloads the body of `res`; returns the file name used (the server's, made safe). */
export async function saveResponse(res, fallbackName) {
  const name = filenameFromDisposition(res.headers.get('Content-Disposition'), fallbackName);
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.hidden = true;
  document.body.appendChild(a);
  try {
    a.click();
  } finally {
    a.remove();
    // The click has already handed the blob to the download; revoking in the next task frees
    // the memory right away (the browser keeps what it needs for the running download).
    setTimeout(() => URL.revokeObjectURL(url), 0);
  }
  return name;
}

/** Reads a File into an ArrayBuffer with FileReader (the bytes are sent as they are). */
export function readFileBytes(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result);
    reader.onerror = () => reject(new Error('The file could not be read. Choose it again.'));
    reader.onabort = () => reject(new Error('Reading the file was cancelled.'));
    reader.readAsArrayBuffer(file);
  });
}
