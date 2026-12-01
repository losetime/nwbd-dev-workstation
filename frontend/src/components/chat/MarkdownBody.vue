<script setup lang="ts">
/** Markdown 正文：只用于 assistant 消息，渲染后用 DOMPurify 消毒。 */
import DOMPurify from "dompurify";
import { marked } from "marked";
import { computed } from "vue";

const props = defineProps<{ content: string }>();

marked.setOptions({ gfm: true, breaks: true });

const html = computed(() => DOMPurify.sanitize(marked.parse(props.content ?? "") as string));
</script>

<template>
    <div class="md-body" v-html="html"></div>
</template>

<style scoped>
.md-body {
    font-size: 13px;
    line-height: 1.75;
    color: var(--color-ink-soft);
    word-break: break-word;
}

.md-body :deep(> :first-child) {
    margin-top: 0;
}

.md-body :deep(> :last-child) {
    margin-bottom: 0;
}

.md-body :deep(h1),
.md-body :deep(h2),
.md-body :deep(h3),
.md-body :deep(h4) {
    margin: 12px 0 6px;
    font-family: var(--font-display);
    font-weight: 600;
    color: var(--color-ink);
}

.md-body :deep(h1) { font-size: 15px; }
.md-body :deep(h2) { font-size: 14px; }
.md-body :deep(h3),
.md-body :deep(h4) { font-size: 13px; }

.md-body :deep(p) {
    margin: 6px 0;
}

.md-body :deep(ul),
.md-body :deep(ol) {
    margin: 6px 0;
    padding-left: 18px;
}

.md-body :deep(li) {
    margin: 2px 0;
}

.md-body :deep(li::marker) {
    color: var(--color-ink-faint);
}

.md-body :deep(a) {
    color: var(--color-accent);
    text-decoration: underline;
    text-underline-offset: 2px;
}

.md-body :deep(code) {
    border: 1px solid var(--color-line);
    background: var(--color-paper);
    padding: 0 3px;
    font-family: var(--font-mono);
    font-size: 12px;
    color: var(--color-ink);
}

.md-body :deep(pre) {
    margin: 8px 0;
    overflow-x: auto;
    border: 1px solid var(--color-line);
    background: var(--color-paper);
    padding: 8px 10px;
}

.md-body :deep(pre code) {
    border: 0;
    background: transparent;
    padding: 0;
    font-size: 12px;
    line-height: 1.6;
}

.md-body :deep(blockquote) {
    margin: 8px 0;
    border-left: 2px solid var(--color-line);
    padding-left: 10px;
    color: var(--color-ink-faint);
}

.md-body :deep(table) {
    margin: 8px 0;
    width: 100%;
    border-collapse: collapse;
    font-size: 12px;
}

.md-body :deep(th),
.md-body :deep(td) {
    border: 1px solid var(--color-line);
    padding: 4px 6px;
    text-align: left;
    vertical-align: top;
}

.md-body :deep(th) {
    background: var(--color-paper);
    color: var(--color-ink);
    font-weight: 500;
}

.md-body :deep(hr) {
    margin: 10px 0;
    border: 0;
    border-top: 1px solid var(--color-line);
}
</style>
