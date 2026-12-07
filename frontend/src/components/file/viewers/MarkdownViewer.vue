<script setup lang="ts">
import { computed } from "vue";
import DOMPurify from "dompurify";
import { marked } from "marked";

const props = defineProps<{ text: string }>();

const html = computed(() => {
    const raw = marked.parse(props.text, { async: false }) as string;
    return DOMPurify.sanitize(raw);
});
</script>

<template>
    <div class="h-full overflow-auto bg-white px-8 py-6">
        <article class="markdown-preview" v-html="html"></article>
    </div>
</template>

<style scoped>
.markdown-preview {
    color: #1f2937;
    font-size: 14px;
    line-height: 1.75;
    word-break: break-word;
}
.markdown-preview :deep(h1),
.markdown-preview :deep(h2),
.markdown-preview :deep(h3),
.markdown-preview :deep(h4) {
    margin: 1.2em 0 0.6em;
    font-weight: 600;
    line-height: 1.35;
    color: #111827;
}
.markdown-preview :deep(h1) {
    font-size: 1.7em;
    border-bottom: 1px solid #e5e7eb;
    padding-bottom: 0.3em;
}
.markdown-preview :deep(h2) {
    font-size: 1.4em;
    border-bottom: 1px solid #eef0f3;
    padding-bottom: 0.25em;
}
.markdown-preview :deep(h3) {
    font-size: 1.2em;
}
.markdown-preview :deep(p) {
    margin: 0.6em 0;
}
.markdown-preview :deep(ul),
.markdown-preview :deep(ol) {
    margin: 0.6em 0;
    padding-left: 1.6em;
}
.markdown-preview :deep(li) {
    margin: 0.2em 0;
}
.markdown-preview :deep(blockquote) {
    margin: 0.8em 0;
    padding: 0.4em 1em;
    border-left: 3px solid #d1d5db;
    color: #4b5563;
    background: #f9fafb;
}
.markdown-preview :deep(code) {
    padding: 0.15em 0.35em;
    border-radius: 4px;
    background: #f3f4f6;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 0.9em;
}
.markdown-preview :deep(pre) {
    margin: 0.8em 0;
    padding: 0.8em 1em;
    overflow: auto;
    border-radius: 6px;
    background: #f3f4f6;
}
.markdown-preview :deep(pre code) {
    padding: 0;
    background: transparent;
}
.markdown-preview :deep(table) {
    width: 100%;
    margin: 0.8em 0;
    border-collapse: collapse;
    font-size: 0.95em;
}
.markdown-preview :deep(th),
.markdown-preview :deep(td) {
    border: 1px solid #e5e7eb;
    padding: 0.4em 0.6em;
    text-align: left;
}
.markdown-preview :deep(th) {
    background: #f9fafb;
    font-weight: 600;
}
.markdown-preview :deep(img) {
    max-width: 100%;
}
.markdown-preview :deep(a) {
    color: #2563eb;
    text-decoration: underline;
}
.markdown-preview :deep(hr) {
    margin: 1.2em 0;
    border: 0;
    border-top: 1px solid #e5e7eb;
}
</style>
