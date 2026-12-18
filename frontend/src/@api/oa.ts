/** 总体工作台对接接口：SSO 票据交换与「回到总体」领取回跳地址。 */
import { request } from "@/@api/http";
import type { AuthUser } from "@/store/auth";

export interface SSOExchangeResult {
    ok: boolean;
    user: AuthUser;
    token: string;
    expiresAt?: string;
}

export interface OAReturnResult {
    targetUrl: string;
    workspace: string;
    expiresAt?: string;
}

/** 用总体正向票据换取本地会话（不重试；票据 30 秒一次性）。 */
export function exchangeSSOTicket(ticket: string): Promise<SSOExchangeResult> {
    return request<SSOExchangeResult>("/api/auth/sso/exchange", {
        method: "POST",
        body: JSON.stringify({ ticket }),
    });
}

/** 用当前会话领取一次性反向票，返回总体 targetUrl（原样导航，不改写）。 */
export function getOAReturnUrl(): Promise<OAReturnResult> {
    return request<OAReturnResult>("/api/auth/oa-return", { method: "POST" });
}
