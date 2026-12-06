export const SUPPORT_MAX_IMAGE_BYTES = 5 * 1024 * 1024
export const SUPPORT_COMPRESS_IMAGE_BYTES = 3 * 1024 * 1024
const imageTypes = ['image/png', 'image/jpeg', 'image/webp']

export class SupportImageError extends Error {
  constructor(public readonly code: 'invalidImage' | 'imageTooLarge' | 'imageDimensions') {
    super(code)
  }
}

function checkAborted(signal?: AbortSignal) {
  if (signal?.aborted) throw new DOMException('Aborted', 'AbortError')
}

function decodeImage(url: string, signal?: AbortSignal): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    const cleanup = () => { img.onload = null; img.onerror = null; signal?.removeEventListener('abort', abort) }
    const abort = () => { cleanup(); img.src = ''; reject(new DOMException('Aborted', 'AbortError')) }
    img.onload = () => { cleanup(); resolve(img) }
    img.onerror = () => { cleanup(); reject(new SupportImageError('invalidImage')) }
    signal?.addEventListener('abort', abort, { once: true })
    if (signal?.aborted) { abort(); return }
    img.src = url
  })
}

/** Preserve screenshot dimensions. Try lossless PNG first, then only high-quality
 * WebP from the original pixels. Never repeatedly recompress or shrink text. */
export async function prepareSupportImage(file: File, signal?: AbortSignal): Promise<File> {
  checkAborted(signal)
  if (!file.size || !imageTypes.includes(file.type)) throw new SupportImageError('invalidImage')
  if (file.size <= SUPPORT_COMPRESS_IMAGE_BYTES) return file

  const url = URL.createObjectURL(file)
  let canvas: HTMLCanvasElement | undefined
  try {
    const img = await decodeImage(url, signal)
    checkAborted(signal)
    const width = img.naturalWidth, height = img.naturalHeight
    if (!width || !height || width > 8192 || height > 8192 || width * height > 12000000) throw new SupportImageError('imageDimensions')
    canvas = document.createElement('canvas')
    canvas.width = width; canvas.height = height
    const context = canvas.getContext('2d')
    if (context) {
      context.drawImage(img, 0, 0)
      for (const [mime, quality] of [['image/png', undefined], ['image/webp', 0.95], ['image/webp', 0.92], ['image/webp', 0.90]] as const) {
        checkAborted(signal)
        const blob = await new Promise<Blob | null>(resolve => {
          try { canvas!.toBlob(resolve, mime, quality) } catch { resolve(null) }
        })
        checkAborted(signal)
        if (blob?.type === mime && blob.size > 0 && blob.size < file.size && blob.size <= SUPPORT_MAX_IMAGE_BYTES) {
          const name = file.name.replace(/\.[^.]*$/, '') || 'screenshot'
          return new File([blob], `${name}.${mime === 'image/png' ? 'png' : 'webp'}`, { type: mime, lastModified: file.lastModified })
        }
      }
    }
    // Keep an already-valid original if encoding cannot improve it. Otherwise,
    // ask for a smaller screenshot instead of sacrificing its legibility.
    if (file.size <= SUPPORT_MAX_IMAGE_BYTES) return file
    throw new SupportImageError('imageTooLarge')
  } finally {
    URL.revokeObjectURL(url)
    if (canvas) { canvas.width = 0; canvas.height = 0 }
  }
}
