/** 登录状态。调用时机：路由守卫检查、布局页显示用户、用户信息页展示令牌。 */

import { ref } from "vue";

import { request } from "@/@api/http";

export interface Capability {
    capabilityCode: string;
    name: string;
    menu?: string;
    domain: string;
    actions: string[];
    version?: string | number;
}

export interface AuthUser {
    id: string;
    name: string;
    dept: string;
    title: string;
    job_type: string;
    level: string;
    status: string;
    avatar?: string;
    perms: string[];
    unionid?: string;
    userid?: string;
    /** 总体工作台对接字段（OA 关闭时通常为空） */
    staffId?: string;
    subUnitId?: string;
    roleIds?: string[];
    capabilities?: Capability[];
    oaEnabled?: boolean;
    oaReturnEnabled?: boolean;
    oaBaseUrl?: string;
}

const TOKEN_KEY = "nwbd_ws_token";

const user = ref<AuthUser | null>(null);
const token = ref<string>(localStorage.getItem(TOKEN_KEY) ?? "");
const ready = ref(false);

let loading: Promise<void> | null = null;

/** 首次进入时校验登录态，失败即认定为未登录。 */
async function ensure(): Promise<void> {
    if (ready.value) return;
    if (loading) return loading;
    loading = (async () => {
        try {
            user.value = await request<AuthUser>("/api/auth/me");
        } catch {
            user.value = null;
        } finally {
            ready.value = true;
            loading = null;
        }
    })();
    return loading;
}

/** 登录成功后写入会话；令牌只在本次登录时由服务端返回一次。 */
function setSession(current: AuthUser, plainToken?: string): void {
    user.value = current;
    if (plainToken) {
        token.value = plainToken;
        localStorage.setItem(TOKEN_KEY, plainToken);
    }
    ready.value = true;
}

function clear(): void {
    user.value = null;
    token.value = "";
    localStorage.removeItem(TOKEN_KEY);
    ready.value = true;
}

/** 是否有某个界面权限（旧 ui_perms，仅在 OA 未启用时作为兜底）。 */
function can(key: string): boolean {
    return (user.value?.perms ?? []).includes(key);
}

/** 是否开启总体对接能力模式。 */
function oaEnabled(): boolean {
    return user.value?.oaEnabled === true;
}

/**
 * 能力判断：能力码存在且 actions 非空并包含所需动作（默认 VIEW）。
 * OA 未启用时一律返回 false，由调用方回退到旧的 ui_perms 逻辑。
 */
function hasCapability(code: string, action = "VIEW"): boolean {
    if (!oaEnabled()) return false;
    const cap = (user.value?.capabilities ?? []).find((item) => item.capabilityCode === code);
    if (!cap || !cap.actions || cap.actions.length === 0) return false;
    if (!action) return true;
    return cap.actions.includes(action);
}

/** 返回某个能力当前可用的动作列表（OA 未启用时返回空数组）。 */
function capabilityActions(code: string): string[] {
    if (!oaEnabled()) return [];
    const cap = (user.value?.capabilities ?? []).find((item) => item.capabilityCode === code);
    return cap?.actions ?? [];
}

/** 退出登录：先吊销服务端令牌，再清本地状态。 */
async function logout(): Promise<void> {
    try {
        await request("/api/auth/logout", { method: "POST" });
    } catch {
        // 网络失败也继续清本地状态
    }
    clear();
}

/** 强制刷新登录态。 */
async function refresh(): Promise<void> {
    ready.value = false;
    loading = null;
    await ensure();
}

export function useAuth() {
    return {
        user,
        token,
        ready,
        ensure,
        refresh,
        setSession,
        clear,
        logout,
        can,
        oaEnabled,
        hasCapability,
        capabilityActions,
    };
}
