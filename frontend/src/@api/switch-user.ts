/** 切换用户：登录后可临时切换到其他真实员工（由 NWBD_WS_ACT_AS_ENABLED 控制）。 */

import { request } from "@/@api/http";
import type { AuthUser } from "@/store/auth";

export interface SwitchablePerson {
    id: string;
    name: string;
    job_type: string;
    dept: string;
    title: string;
}

export interface AuthConfig {
    enabled: boolean;
    switchUser: boolean;
}

/** 公开登录配置（同时告诉我们「切换用户」是否打开）。 */
export function getAuthConfig(): Promise<AuthConfig> {
    return request<AuthConfig>("/api/auth/config");
}

/** 可切换的真实员工（钉钉通讯录同步的账号）。 */
export async function listSwitchablePeople(): Promise<SwitchablePerson[]> {
    const data = await request<{ items: SwitchablePerson[]; total: number }>("/api/switch-user/people");
    return data.items;
}

/** 把当前会话切换成指定员工。 */
export function switchUser(userId: string): Promise<{ ok: boolean; user: AuthUser; token: string }> {
    return request<{ ok: boolean; user: AuthUser; token: string }>("/api/switch-user", {
        method: "POST",
        body: JSON.stringify({ user_id: userId }),
    });
}
