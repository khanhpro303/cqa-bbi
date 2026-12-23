// A Word file as one HTML document, for the frame an html artifact uses: the
// frame runs no script and loads nothing, so what a customer wrote in the
// file cannot reach the app. docx-preview loads only when it is needed.
export async function docxHTML(blob: Blob): Promise<string> {
  const { parseAsync, renderDocument } = await import('docx-preview')
  const options = {
    // Text follows the width of the card, the panel or the phone.
    ignoreWidth: true,
    ignoreHeight: true,
    // Pictures go inside the document: the frame loads no blob: URL.
    useBase64URL: true,
    // Embedded html parts stay out.
    renderAltChunks: false,
  }
  const nodes = await renderDocument(await parseAsync(blob, options), options)
  const holder = document.implementation.createHTMLDocument('').createElement('div')
  holder.append(...nodes)
  return `${holder.innerHTML}<style>${PAGE_CSS}</style>`
}

const PAGE_CSS = `
body { margin: 0; background: #fff; color: #000; }
.docx-wrapper { padding: 0 !important; background: #fff !important; display: block !important; }
.docx-wrapper > section.docx { box-shadow: none !important; margin: 0 !important; padding: 20px 24px !important; width: auto !important; min-height: 0 !important; overflow-x: auto; }
.docx-wrapper > section.docx + section.docx { border-top: 1px solid #ddd; }
img { max-width: 100%; height: auto; }
`
