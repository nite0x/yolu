export interface PlannedSubtask {title: string; objective: string; acceptance_criteria: string[]; depends_on?: number[]}
export interface ReviewedPlan {text: string; subtasks: PlannedSubtask[]}

/** User-reviewed JSON is checked before the backend performs authoritative validation. */
export function parseReviewedPlan(text: string, subtasksJSON: string): ReviewedPlan {
  if (text.length > 32000) throw new Error("Plan is too long")
  const input: unknown = JSON.parse(subtasksJSON.trim() || "[]")
  if (!Array.isArray(input) || input.length > 50) throw new Error("Expected at most 50 subtasks")
  const subtasks = input.map((item: unknown, index): PlannedSubtask => {
    if (!item || typeof item !== "object") throw new Error(`Subtask ${index + 1} must be an object`)
    const record = item as Record<string, unknown>
    if (typeof record.title !== "string" || !record.title.trim() || typeof record.objective !== "string") throw new Error(`Subtask ${index + 1} needs a title and objective`)
    const criteria = record.acceptance_criteria ?? []
    if (!Array.isArray(criteria) || criteria.some(value => typeof value !== "string")) throw new Error(`Subtask ${index + 1} has invalid acceptance criteria`)
    const dependencies = record.depends_on ?? []
    if (!Array.isArray(dependencies) || dependencies.some(value => !Number.isInteger(value) || value < 0 || value >= input.length || value === index)) throw new Error(`Subtask ${index + 1} has invalid dependencies`)
    return {title: record.title.trim(), objective: record.objective, acceptance_criteria: criteria as string[], depends_on: dependencies as number[]}
  })
  return {text, subtasks}
}
