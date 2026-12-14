/** 通用 MCP 连接清单。 */

import { request } from "@/@api/http";

export interface McpManifest {
    schema: string;
    name: string;
    platform: string;
    transport: "stdio";
    version: string;
    install: {
        type: string;
        url: string;
        sha256: string;
    };
    launch: {
        command: string;
        args: string[];
    };
    notes: string[];
}

/** 获取给 Agent 的通用连接清单（免登录接口）。 */
export function getMcpManifest(): Promise<McpManifest> {
    return request<McpManifest>("/api/mcp/manifest");
}
