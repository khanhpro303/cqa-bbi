// pdf.js, loaded only when a person looks at a PDF. The legacy build runs on
// older phones too.
import { PDFWorker, getDocument, type PDFDocumentLoadingTask } from 'pdfjs-dist/legacy/build/pdf.min.mjs'
import PdfWorker from 'pdfjs-dist/legacy/build/pdf.worker.min.mjs?worker'
import { PDFJS_ASSETS } from 'virtual:pdfjs-assets'

// One worker for every PDF. It is handed to pdf.js rather than left to it:
// closing a document destroys a worker that pdf.js made itself, and the next
// document (the panel opening as the hover card closes) would then fail.
let worker: PDFWorker | null = null

export function openPdf(data: Uint8Array): PDFDocumentLoadingTask {
  // (pdf.js's types say port is null.)
  worker ||= new PDFWorker({ port: new PdfWorker() as unknown as null })
  return getDocument({
    worker,
    data,
    // Scans (JBIG2, JPEG 2000), and fonts a PDF names but does not carry.
    wasmUrl: `${PDFJS_ASSETS}wasm/`,
    cMapUrl: `${PDFJS_ASSETS}cmaps/`,
    standardFontDataUrl: `${PDFJS_ASSETS}standard_fonts/`,
    iccUrl: `${PDFJS_ASSETS}iccs/`,
    stopAtErrors: false,
  })
}
