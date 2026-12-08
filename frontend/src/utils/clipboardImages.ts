/** 只提取图片；优先使用文件列表，避免同一张图片被重复添加。 */
export function clipboardImages(data: DataTransfer | null): File[] {
  if (!data) return []
  const files = Array.from(data.files || []).filter(file => file.type.startsWith('image/'))
  if (files.length) return files

  return Array.from(data.items || [])
    .filter(item => item.kind === 'file' && item.type.startsWith('image/'))
    .map(item => item.getAsFile())
    .filter((file): file is File => file !== null)
}
