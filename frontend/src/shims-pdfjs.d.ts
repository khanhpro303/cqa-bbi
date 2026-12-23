// The legacy build has no types of its own; it has the main build's API.
declare module 'pdfjs-dist/legacy/build/pdf.min.mjs' {
  export * from 'pdfjs-dist'
}

// Where the build puts pdf.js's fonts, character maps and image decoders
// (vite.config.ts).
declare module 'virtual:pdfjs-assets' {
  export const PDFJS_ASSETS: string
}
