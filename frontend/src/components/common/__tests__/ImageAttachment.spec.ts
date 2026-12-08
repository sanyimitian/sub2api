import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import ImageAttachment from '../ImageAttachment.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
let wrapper: VueWrapper | undefined
afterEach(() => { wrapper?.unmount(); wrapper = undefined; document.body.innerHTML = '' })

function openAttachment(removeDisabled = false) {
  wrapper = mount(ImageAttachment, {
    attachTo: document.body,
    props: { src: 'blob:original', name: '截图.png', previewLabel: '查看图片', removeLabel: '移除图片', removeDisabled },
  })
  const dialog = document.querySelector('dialog')!
  // 测试环境没有原生对话框方法；浏览器负责实际的顶层显示和焦点隔离。
  dialog.showModal = vi.fn(() => { dialog.open = true })
  dialog.close = vi.fn(() => { dialog.open = false })
  return { view: wrapper, dialog }
}

describe('图片附件预览', () => {
  it('缩略图打开原附件地址，关闭后焦点回到缩略图', async () => {
    const { view, dialog } = openAttachment()
    const thumbnail = view.get('.image-attachment-thumbnail')
    await thumbnail.trigger('click')
    expect(dialog.open).toBe(true)
    expect(dialog.querySelector('img')?.getAttribute('src')).toBe('blob:original')
    expect(document.activeElement).toBe(dialog.querySelector('button'))
    dialog.querySelector('button')!.click()
    expect(dialog.open).toBe(false)
    expect(document.activeElement).toBe(thumbnail.element)
    expect(view.emitted('remove')).toBeUndefined()
  })
  it('移除按钮仅移除附件，不打开预览；禁用移除时仍可预览', async () => {
    const { view, dialog } = openAttachment()
    await view.get('.image-attachment-remove').trigger('click')
    expect(view.emitted('remove')).toHaveLength(1)
    expect(dialog.showModal).not.toHaveBeenCalled()
    await view.setProps({ removeDisabled: true })
    await view.get('.image-attachment-remove').trigger('click')
    expect(view.emitted('remove')).toHaveLength(1)
    await view.get('.image-attachment-thumbnail').trigger('click')
    expect(dialog.open).toBe(true)
  })
  it('关闭快捷键不冒泡到客服窗口，点击遮罩也能关闭', async () => {
    const { view, dialog } = openAttachment()
    await view.get('.image-attachment-thumbnail').trigger('click')
    const escaped = vi.fn()
    document.addEventListener('keydown', escaped)
    try {
      dialog.querySelector('button')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
      expect(dialog.open).toBe(false)
      expect(escaped).not.toHaveBeenCalled()
      await view.get('.image-attachment-thumbnail').trigger('click')
      dialog.click()
      expect(dialog.open).toBe(false)
    } finally { document.removeEventListener('keydown', escaped) }
  })
  it('替换图片或卸载附件时关闭预览', async () => {
    const { view, dialog } = openAttachment()
    await view.get('.image-attachment-thumbnail').trigger('click')
    await view.setProps({ src: 'blob:replacement' })
    expect(dialog.open).toBe(false)
    await view.get('.image-attachment-thumbnail').trigger('click')
    expect(dialog.querySelector('img')?.getAttribute('src')).toBe('blob:replacement')
    view.unmount(); wrapper = undefined
    expect(dialog.open).toBe(false)
    expect(document.querySelector('dialog')).toBeNull()
  })
})
