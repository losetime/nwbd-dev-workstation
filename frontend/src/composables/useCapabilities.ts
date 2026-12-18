/** 总体能力权限辅助：菜单/按钮显隐用登录时的 capabilities 快照，写操作由后端实时 check 兜底。 */
import { computed } from "vue";

import { useAuth } from "@/store/auth";

export function useCapabilities() {
    const auth = useAuth();
    const oaEnabled = computed(() => auth.user.value?.oaEnabled === true);

    /**
     * 是否具备某能力动作（默认 VIEW）。
     * OA 未启用时返回 true，保持原有 ui_perms / 业务关系逻辑不变。
     */
    function has(code: string, action = "VIEW"): boolean {
        if (!oaEnabled.value) return true;
        return auth.hasCapability(code, action);
    }

    function actionsOf(code: string): string[] {
        return auth.capabilityActions(code);
    }

    return { oaEnabled, has, actionsOf };
}
