/** nwai 本地执行端授权接口。 */

import { request } from "@/@api/http";

export interface NwaiAuthorizeInfo {
    user: { id: string; name: string; dept?: string; job_type?: string };
    device: string;
    state: string;
    redirect_uri: string;
}

export function getNwaiAuthorizeInfo(params: {
    state: string;
    code_challenge: string;
    redirect_uri: string;
    device: string;
}): Promise<NwaiAuthorizeInfo> {
    const search = new URLSearchParams({
        state: params.state,
        code_challenge: params.code_challenge,
        redirect_uri: params.redirect_uri,
        device: params.device,
    });
    return request<NwaiAuthorizeInfo>(`/api/nwai/authorize/info?${search.toString()}`);
}

export function confirmNwaiAuthorize(payload: {
    state: string;
    code_challenge: string;
    redirect_uri: string;
    device: string;
    approve: boolean;
}): Promise<{ redirect: string }> {
    return request<{ redirect: string }>("/api/nwai/authorize/confirm", {
        method: "POST",
        body: JSON.stringify(payload),
    });
}
