<template>
  <div class="task-description-editor">
    <label class="task-description-label" @mousedown.prevent="focusEditor">
      {{ $gettext('Description') }}
    </label>
    <div
      ref="editorRef"
      class="task-description-field"
      contenteditable="true"
      role="textbox"
      aria-multiline="true"
      :aria-label="$gettext('Description')"
      spellcheck="true"
      @input="onInput"
      @blur="onBlur"
      @paste="onPaste"
      @keydown="onKeydown"
      @click="onClick"
      @compositionstart="onCompositionStart"
      @compositionend="onCompositionEnd"
    />
  </div>
</template>

<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import { useGettext } from 'vue3-gettext'
import { splitTaskLinks } from '../../composables/taskLinks'

defineOptions({ name: 'TaskDescriptionEditor' })

const { $gettext } = useGettext()

const props = defineProps<{ modelValue: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const editorRef = ref<HTMLElement | null>(null)
const composing = ref(false)

function createLinkSpan(label: string, href: string): HTMLElement {
  const span = document.createElement('span')
  span.className = 'task-description-link'
  span.dataset.href = href
  span.setAttribute('role', 'link')
  span.textContent = label
  return span
}

function render(text: string): void {
  const el = editorRef.value
  if (!el) return
  const parts = splitTaskLinks(text)
  el.replaceChildren(
    ...parts.map((part) =>
      part.href ? createLinkSpan(part.text, part.href) : document.createTextNode(part.text)
    )
  )
  resize()
}

function readText(el: HTMLElement): string {
  return (el.textContent || '').replace(/\u00a0/g, ' ')
}

function resize(): void {
  const el = editorRef.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.max(160, el.scrollHeight + 2)}px`
}

function syncFromModel(value: string): void {
  if (composing.value) return
  const el = editorRef.value
  if (!el) return
  const next = value || ''
  const current = el.childNodes.length > 0 ? readText(el) : ''
  if (current === next) return
  render(next)
}

function emitCurrent(): void {
  const el = editorRef.value
  if (!el) return
  emit('update:modelValue', readText(el))
  resize()
}

function onInput(event: InputEvent): void {
  if (event.isComposing || composing.value) {
    resize()
    return
  }
  emitCurrent()
}

function onCompositionStart(): void {
  composing.value = true
}

function onCompositionEnd(): void {
  composing.value = false
  emitCurrent()
}

function onBlur(): void {
  const el = editorRef.value
  if (el) render(readText(el))
}

function focusEditor(): void {
  editorRef.value?.focus()
}

function insertPlainText(text: string): void {
  const el = editorRef.value
  if (!el) return
  const selection = window.getSelection()
  if (!selection || selection.rangeCount === 0) return
  const range = selection.getRangeAt(0)
  if (!el.contains(range.commonAncestorContainer)) return
  range.deleteContents()
  const node = document.createTextNode(text)
  range.insertNode(node)
  range.setStartAfter(node)
  range.collapse(true)
  selection.removeAllRanges()
  selection.addRange(range)
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Enter' || event.isComposing) return
  event.preventDefault()
  insertPlainText('\n')
  emitCurrent()
}

function onPaste(event: ClipboardEvent): void {
  event.preventDefault()
  insertPlainText(event.clipboardData?.getData('text/plain') ?? '')
  emitCurrent()
}

function onClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  const link = target?.closest<HTMLElement>('.task-description-link')
  if (!link || !editorRef.value?.contains(link)) return
  const href = link.dataset.href
  if (!href) return
  if (event.ctrlKey || event.metaKey) {
    event.preventDefault()
    event.stopPropagation()
    window.open(href, '_blank', 'noopener,noreferrer')
  }
}

watch(
  () => props.modelValue,
  (value) => syncFromModel(value || '')
)

onMounted(() => {
  render(props.modelValue || '')
  nextTick(resize)
})
</script>

<style scoped>
.task-description-editor {
  display: flex;
  flex-direction: column;
}
.task-description-label {
  display: block;
  margin-bottom: 6px;
  font-size: 0.78rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  color: var(--oc-role-on-surface-variant, #40484c);
  cursor: default;
}
.task-description-field {
  width: 100%;
  box-sizing: border-box;
  min-height: 160px;
  padding: 10px 12px;
  border: 1px solid var(--oc-role-outline-variant, #bfc8cc);
  border-radius: 10px;
  background: var(--oc-role-surface-container-low, #f4f6f7);
  color: var(--oc-role-on-surface, #191c1d);
  font-size: 0.9rem;
  line-height: 1.55;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  overflow-y: hidden;
  outline: none;
  transition:
    border-color 0.15s ease,
    box-shadow 0.15s ease,
    background-color 0.15s ease;
}
.task-description-field:focus {
  border-color: var(--oc-role-secondary, #20434f);
  background: var(--oc-role-surface-container-lowest, #ffffff);
  box-shadow: 0 0 0 3px rgba(32, 67, 79, 0.16);
}
.task-description-field :deep(.task-description-link) {
  color: var(--oc-role-secondary, #20434f);
  font-weight: 500;
  text-decoration: underline;
  text-decoration-thickness: 1.5px;
  text-underline-offset: 2px;
  cursor: pointer;
}
</style>
