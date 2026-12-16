/** 复制文本到剪贴板：优先 Clipboard API，不可用时退回 execCommand。 */
export async function copyText(text: string): Promise<boolean> {
    if (!text) return false;
    if (typeof navigator !== "undefined" && navigator.clipboard && window.isSecureContext) {
        try {
            await navigator.clipboard.writeText(text);
            return true;
        } catch {
            // 浏览器拒绝 Clipboard API 时继续走降级方案
        }
    }
    return legacyCopy(text);
}

function legacyCopy(text: string): boolean {
    const textarea = document.createElement("textarea");
    textarea.value = text;
    textarea.setAttribute("readonly", "");
    textarea.style.position = "fixed";
    textarea.style.top = "0";
    textarea.style.left = "-9999px";
    textarea.style.opacity = "0";

    const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    document.body.appendChild(textarea);
    textarea.focus();
    textarea.select();
    textarea.setSelectionRange(0, textarea.value.length);

    let ok = false;
    try {
        ok = document.execCommand("copy");
    } catch {
        ok = false;
    }
    document.body.removeChild(textarea);
    active?.focus?.();
    return ok;
}
