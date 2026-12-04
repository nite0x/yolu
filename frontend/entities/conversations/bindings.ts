import type {DirectoryBindingInput} from "@/api/contracts"

export interface BindingInput extends Omit<DirectoryBindingInput, "access" | "role" | "allow_shared"> {
  project_id?: string; directory?: string; access: "read" | "write"; role?: "primary" | "additional";
}
export interface SessionTarget { yolu_assistant?: boolean; cloud_environment?: string; project_id?: string; cwd?: string; access?: "read" | "write"; bindings?: BindingInput[] }
