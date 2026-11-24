/** 资源视图：研发部人员负荷。 */
import { request } from "@/@api/http";

export interface ResourceSummary {
    people: number;
    assignments: number;
    open_tasks: number;
    overdue: number;
    month: string;
    workdays: number;
    standard_hours: number;
    /** 当月有完成任务的人的平均完成率；没人有完成任务时为 null。 */
    avg_completion: number | null;
    completion_people: number;
    /** 全部可见人员的平均饱和度。 */
    avg_saturation: number;
    /** 当月 0 工时人数。 */
    zero_hours: number;
    overload: number;
    low_load: number;
}

export interface ResourcePerson {
    id: string;
    name: string;
    dept: string;
    job_type: string;
    title: string;
    level: string;
    project_open: number;
    daily_open: number;
    open_total: number;
    overdue: number;
    release_date: string | null;
    /** 选中月份的按时完成率；没有可统计任务时为 null。 */
    completion_rate: number | null;
    /** 选中月份的工时饱和度（%）。 */
    saturation: number;
    completed_tasks: number;
    on_time_tasks: number;
}

export interface ResourceTask {
    id: string;
    title: string;
    status: string;
    priority: string;
    plan_start: string | null;
    plan_due: string | null;
    project_id: string;
    project_name: string;
    task_type: string;
    daily: boolean;
    overdue: boolean;
}

export interface ResourcesResult {
    summary: ResourceSummary;
    items: ResourcePerson[];
}

export function listResources(month?: string): Promise<ResourcesResult> {
    const query = month ? `?month=${encodeURIComponent(month)}` : "";
    return request<ResourcesResult>(`/api/resources${query}`);
}

export function listPersonTasks(id: string): Promise<{ person: { id: string; name: string }; items: ResourceTask[] }> {
    return request(`/api/resources/${id}/tasks`);
}

export function getPersonCalendar(
    id: string,
): Promise<{ person: { id: string; name: string }; start: string; items: ResourceTask[] }> {
    return request(`/api/resources/${id}/calendar`);
}
