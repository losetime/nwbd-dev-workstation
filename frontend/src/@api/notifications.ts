/** 站内通知：例外、待确认、指派与返工。 */
import { query, request } from "@/@api/http";

export interface NotificationItem {
    id: string;
    kind: string;
    title: string;
    body: string;
    link: string;
    read_at: string | null;
    created_at: string;
}

export function listNotifications(limit = 30): Promise<{ items: NotificationItem[]; unread: number }> {
    return request(`/api/notifications${query({ limit })}`);
}

export function markNotificationRead(id: string): Promise<{ ok: boolean }> {
    return request(`/api/notifications/${id}/read`, { method: "PATCH" });
}

export function markAllNotificationsRead(): Promise<{ ok: boolean; updated: number }> {
    return request("/api/notifications/read-all", { method: "POST" });
}
