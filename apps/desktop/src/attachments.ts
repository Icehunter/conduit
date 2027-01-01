import type { Message } from "./useChat";

export type Attachment = { name: string; size: number; text?: string; mediaType?: string; data?: string };
const limit = 256 * 1024;

const types: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
  pdf: "application/pdf",
};
function mediaType(file: File) {
  if (Object.values(types).includes(file.type)) return file.type;
  const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
  return file.name.includes(".") && Object.prototype.hasOwnProperty.call(types, ext) ? types[ext] : undefined;
}

function encode(bytes: Uint8Array) {
  const chunks: string[] = [];
  for (let i = 0; i < bytes.length; i += 24576)
    chunks.push(btoa(String.fromCharCode(...bytes.subarray(i, i + 24576))));
  return chunks.join("");
}

export function imageURL(f: Attachment) {
  return f.data && f.mediaType && /^image\/(png|jpeg|gif|webp)$/.test(f.mediaType)
    ? "data:" + f.mediaType + ";base64," + f.data
    : undefined;
}

export function asFile(f: Attachment) {
  if (!f.data) return new File([f.text ?? ""], f.name, { type: "text/plain" });
  const raw = Uint8Array.from(atob(f.data), (c) => c.charCodeAt(0));
  return new File([raw], f.name, { type: f.mediaType });
}

export async function readFiles(files: File[], existing: Attachment[]) {
  let textSize = 0,
    mediaSize = 0;
  for (const f of existing) {
    if (f.data) mediaSize += f.size;
    else textSize += f.size;
  }
  for (const f of files) {
    if (mediaType(f)) mediaSize += f.size;
    else textSize += f.size;
  }
  if (files.length + existing.length > 10 || textSize > limit || mediaSize > 20 * 1024 * 1024)
    throw new Error("Attach up to 10 files totaling 256 KiB of text and 20 MiB of images or PDFs.");
  return Promise.all(
    files.map(async (file) => {
      const bytes = new Uint8Array(await file.arrayBuffer());
      const type = mediaType(file);
      if (type) {
        if (!bytes.length) throw new Error(file.name + " is empty.");
        return { name: file.name, size: file.size, mediaType: type, data: encode(bytes) };
      }
      try {
        if (bytes.includes(0)) throw new Error();
        const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
        return { name: file.name, size: file.size, text };
      } catch {
        throw new Error(`${file.name} isn’t UTF-8 text. Choose text, PNG, JPEG, GIF, WebP or PDF.`);
      }
    }),
  );
}

// Use the CLI's file_content envelope so its memory filters recognize uploads.
export function withFiles(prompt: string, files: Attachment[]) {
  return (
    prompt +
    files
      .filter((f) => !f.data)
      .map((f) => "\n\n<file_content path=" + JSON.stringify(f.name) + ">\n" + f.text + "\n</file_content>")
      .join("")
  );
}

export function displayMessage(row: Message): Message {
  if (row.role !== "user") return row;
  if (!row.content.includes("\n\n<file_content path="))
    return row.media?.length ? { ...row, attachments: row.media } : row;
  const files: Attachment[] = [];
  const content = row.content.replace(
    /\n\n<file_content path=("(?:[^"\\]|\\.)*")>\n([\s\S]*?)\n<\/file_content>(?=\n\n<file_content path=|$)/g,
    (block, name, text) => {
      try {
        files.push({ name: JSON.parse(name), size: new TextEncoder().encode(text).length, text });
        return "";
      } catch {
        return block;
      }
    },
  );
  return { ...row, content, attachments: [...files, ...(row.media ?? [])] };
}
