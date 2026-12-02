import type {TaskContext, TaskPageContext} from "@/entities/tasks/model"
export interface TaskViewProps {
  data: TaskContext
  context: TaskPageContext
  busy: boolean
  mutate: <T>(suffix: string, body: unknown, method?: string) => Promise<T>
  refresh: () => void
}
