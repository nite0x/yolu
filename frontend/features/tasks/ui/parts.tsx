import type {ReactNode} from "react"
import {CheckCircle2, Circle, CirclePause, CircleX, LoaderCircle} from "lucide-react"
import {uiText} from "@/shared/i18n"
import {Button} from "@/shared/ui/primitives/button"
import {Badge} from "@/shared/ui/primitives/badge"
import {Feedback} from "@/shared/ui/feedback/message"

const statuses: Record<string, string> = {pending: "待处理", reserved: "已预留", uncertain: "执行状态待确认", running: "执行中", waiting: "等待处理", completed: "已完成", failed: "失败", canceled: "已取消", interrupted: "已中断", starting: "启动中", succeeded: "执行成功", accepted: "已验收"}
const stages: Record<string, string> = {planning: "规划", preparing: "准备", executing: "执行", verifying: "验证", delivering: "交付"}
export function statusLabel(value: string) {return uiText(statuses[value] || value)}
export function stageLabel(value: string) {return uiText(stages[value] || value)}
export function TaskStatus({value}: {value: string}) {
  const Icon = value === "running" || value === "starting" ? LoaderCircle : value === "completed" || value === "succeeded" ? CheckCircle2 : value === "failed" || value === "canceled" ? CircleX : value === "waiting" ? CirclePause : Circle
  return <Badge variant="outline" className="task-status" data-status={value}><Icon aria-hidden="true" className={value === "running" || value === "starting" ? "motion-safe:animate-spin" : undefined} />{statusLabel(value)}</Badge>
}
export function QueryError({error, retry}: {error: string; retry?: () => void}) {
  if (!error) return null
  return <Feedback tone="error" className="task-query-error">{error}{retry && <Button size="sm" variant="outline" onClick={retry}>{uiText("重试")}</Button>}</Feedback>
}
export function ConsoleSection({title, children, action}: {title: string; children: ReactNode; action?: ReactNode}) {
  return <section className="task-console-section"><div className="task-section-heading"><h2>{title}</h2>{action}</div>{children}</section>
}
export function InlineEmpty({children}: {children: ReactNode}) {return <p className="task-empty-copy">{children}</p>}
export function timestamp(value?: string) {if (!value) return "—"; const date = new Date(value); return Number.isNaN(date.valueOf()) ? value : date.toLocaleString()}
