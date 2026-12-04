import {uiText} from "@/shared/i18n"
import {createContext, Fragment, useContext, useId, useMemo, useState} from "react"
import {useAuiState, type ToolCallMessagePartComponent} from "@assistant-ui/react"
import {ChevronDownIcon, FileDiffIcon, XCircleIcon} from "lucide-react"
import {ToolFallback} from "../components/assistant-ui/elements/tool-fallback.aui"
import {FileTypeIcon} from "@/shared/ui/file-type-icon"
import {ChatFileButton} from "./file-preview"
import {sourceFileReference} from "../model/links"
import {changePathLabel, summarizeFileChanges, type FileChangePaths} from "../model/change-summary"
import {ChatActivityTool, ChatToolResult, toolIcons} from "./tool-activity"
import {toolPresentation} from "../model/tool-presentation"

const ChangePathsContext = createContext<FileChangePaths>({projectRoots: []});
export const ChatChangePathsProvider = ChangePathsContext.Provider;

function ChangeCounts({additions, deletions}: {additions: number; deletions: number}) {
  return <span className="chat-change-counts" role="img" aria-label={uiText("新增 {0} 行，删除 {1} 行", additions, deletions)}><span className="chat-change-added">+{additions}</span><span className="chat-change-deleted">-{deletions}</span></span>;
}

export function ChatChangeSummary() {
  const content = useAuiState(state => state.message.content);
  const paths = useContext(ChangePathsContext);
  const files = useMemo(() => summarizeFileChanges(content), [content]);
  const [expanded, setExpanded] = useState<string[]>([]);
  const [filesOpen, setFilesOpen] = useState(false);
  const filesID = useId();
  if (!files.length) return null;
  const allOpen = filesOpen && files.every(file => expanded.includes(file.path));
  const additions = files.reduce((sum, file) => sum + file.additions, 0);
  const deletions = files.reduce((sum, file) => sum + file.deletions, 0);
  return <section className="chat-change-summary" aria-label={uiText("本轮修改的文件")} title={uiText("根据本轮成功的文件修改记录累计增删行数")}>
    <header className="chat-change-heading">
      <button type="button" className="chat-change-toggle" aria-expanded={filesOpen} aria-controls={filesID} aria-label={uiText("{0}已编辑的 {1} 个文件", filesOpen ? uiText("收起") : uiText("展开"), files.length)} onClick={() => setFilesOpen(current => !current)}>
        <span className="chat-change-icon"><FileDiffIcon aria-hidden="true" /></span>
        <span className="chat-change-title"><strong>{uiText("已编辑 {0} 个文件", files.length)}</strong><span className="flex items-center gap-1 text-xs text-muted-foreground">{uiText("累计")} <ChangeCounts additions={additions} deletions={deletions} /></span></span>
        <ChevronDownIcon aria-hidden="true" className={filesOpen ? "is-open" : ""} />
      </button>
      <button type="button" className="chat-change-view" aria-expanded={allOpen} onClick={() => {setFilesOpen(true); setExpanded(allOpen ? [] : files.map(file => file.path));}}>{allOpen ? uiText("收起变更") : uiText("查看变更")}</button>
    </header>
    <ul id={filesID} className="chat-change-files" hidden={!filesOpen}>{files.map(file => {
      const open = expanded.includes(file.path);
      const {label, fullPath} = changePathLabel(file.path, paths);
      const slash = Math.max(label.lastIndexOf("/"), label.lastIndexOf("\\"));
      return <li key={file.path}>
        <button type="button" className="chat-change-file" title={fullPath} aria-expanded={open} onClick={() => setExpanded(current => open ? current.filter(path => path !== file.path) : [...current, file.path])}>
          <ChevronDownIcon aria-hidden="true" className={open ? "is-open" : ""} />
          <FileTypeIcon path={file.path} />
          <span className="chat-change-path"><span>{label.slice(0, slash + 1)}</span>{label.slice(slash + 1)}</span>
          <ChangeCounts additions={file.additions} deletions={file.deletions} />
        </button>
        {open && <div className="chat-change-preview">
          <div className="chat-change-preview-heading"><span>{uiText("本轮变更记录")}{file.patches.length > 1 ? uiText(" · {0} 次修改", file.patches.length) : ""}</span><ChatFileButton reference={{path: file.path, line: file.line}}>{uiText("打开文件")}</ChatFileButton></div>
          {file.patches.length ? file.patches.map((patch, index) => /* biome-ignore lint/a11y/useSemanticElements: Keep preformatted patch source as the named scrollable reading region. */
            /* biome-ignore lint/a11y/noNoninteractiveTabindex: Overflowing patch source must support keyboard scrolling. */
            /* biome-ignore lint/suspicious/noArrayIndexKey: Historical patch records and their stateless source lines retain their ordered positions. */
            <pre key={index} tabIndex={0} role="region" aria-label={uiText("{0} 第 {1} 次修改的差异", file.path, index + 1)}>{patch.split("\n").map((line, lineIndex) => <span key={lineIndex} className={line.startsWith("+") ? "chat-diff-added" : line.startsWith("-") ? "chat-diff-deleted" : line.startsWith("@@") ? "chat-diff-hunk" : undefined}>{line || " "}</span>)}</pre>) : <p>{uiText("此文件没有可显示的文本差异，或差异预览已达到长度上限。")}</p>}
        </div>}
      </li>;
    })}</ul>
  </section>;
}

export function changedLine(lines: string[]) {
  let current = 0;
  let first: number | undefined;
  for (const line of lines) {
    const hunk = line.match(/^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@/);
    if (hunk) { current = Math.max(1,Number(hunk[1])); first ??= current; continue; }
    if (!current) continue;
    if (line.startsWith("+") && !line.startsWith("+++")) return current;
    if (line.startsWith(" ")) current++;
  }
  return first || 1;
}

function ChangeText({text}: {text: string}) {
  const lines = text.split("\n");
  const headers = lines.flatMap((label,index) => {
    if (/^[+\-@ ]|^\\ /.test(label)) return [];
    const reference = sourceFileReference(label);
    return reference ? [{index,reference,label}] : [];
  });
  const links = new Map(headers.map((header,index) => [header.index,{
    ...header.reference,
    line: /(?:#L?\d+|:\d+(?:-\d+)?(?::\d+)?)$/i.test(header.label) ? header.reference.line : changedLine(lines.slice(header.index+1,headers[index+1]?.index)),
  }]));
  return <pre className="aui-tool-fallback-args-value bg-muted/50 text-foreground/90 rounded-md p-2.5 text-xs break-words whitespace-pre-wrap">{lines.map((line,index) => {
    const reference = links.get(index);
    // biome-ignore lint/suspicious/noArrayIndexKey: Source lines are stateless positions within one patch snapshot.
    return <Fragment key={index}>{reference ? <ChatFileButton reference={reference}>{line}</ChatFileButton> : line}{index<lines.length-1?"\n":""}</Fragment>;
  })}</pre>;
}

export const ChatToolFallback: ToolCallMessagePartComponent = props => {
  if (props.approval || props.status?.type === "requires-action") return <ToolFallback {...props} />;
  if (typeof props.args?.changes !== "string") return <ChatActivityTool {...props} />;
  const summary = toolPresentation(props);
  return <ToolFallback.Root className="chat-tool-activity" data-state={summary.state}>
    <ToolFallback.Trigger className={summary.state === "failed" ? "text-xs text-destructive" : "text-xs"} toolName={props.toolName} status={props.status} responseDeliveryStatus={props.responseDeliveryStatus} label={summary.label} icon={summary.state === "failed" ? XCircleIcon : toolIcons.edit} />
    <ToolFallback.Content>
      <ToolFallback.Error status={props.status} />
      <div className="aui-tool-fallback-args"><ChangeText text={props.args.changes} />{typeof props.args.cwd === "string" && <p className="text-xs text-muted-foreground break-all">{uiText("工作目录 ·")}{" "}{props.args.cwd}</p>}</div>
      <ChatToolResult result={props.result} />
    </ToolFallback.Content>
  </ToolFallback.Root>;
};
