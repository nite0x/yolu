import type {Element, Root} from "hast"
import ReactMarkdown, {type Components, type Options} from "react-markdown"
import remarkGfm from "remark-gfm"
import {cn} from "@/shared/lib/utils"
import {MarkdownTable, TableColumnHandle, TableRowHandle} from "./markdown-table"

const gfmPlugins = [remarkGfm]
const previewRehypePlugins = [() => preserveDocumentBreaks]

function preserveDocumentBreaks({children}: Root | Element) {
  // API documents often use inline <br> in table cells. Keep those breaks
  // while leaving other raw HTML to the renderer's skipHtml behavior.
  for (const [index, node] of children.entries()) {
    if (node.type === "raw" && /^<br\s*\/?>$/i.test(node.value)) {
      children[index] = {type: "element", tagName: "br", properties: {}, children: []}
    } else if (node.type === "element") {
      preserveDocumentBreaks(node)
    }
  }
}

export function MarkdownDocument({
  children,
  components = markdownElements,
  urlTransform,
}: Pick<Options, "children" | "components" | "urlTransform">) {
  return (
    <ReactMarkdown
      components={components}
      urlTransform={urlTransform}
      remarkPlugins={gfmPlugins}
      rehypePlugins={previewRehypePlugins}
      skipHtml
    >
      {children}
    </ReactMarkdown>
  )
}

export const markdownElements = {
  h1: ({node: _node, className, ...props}) => (
    <h1
      className={cn("aui-md-h1 mt-5 mb-2 scroll-m-20 text-xl font-semibold first:mt-0 last:mb-0", className)}
      {...props}
    />
  ),
  h2: ({node: _node, className, ...props}) => (
    <h2
      className={cn("aui-md-h2 mt-5 mb-2 scroll-m-20 text-lg font-semibold first:mt-0 last:mb-0", className)}
      {...props}
    />
  ),
  h3: ({node: _node, className, ...props}) => (
    <h3
      className={cn(
        "aui-md-h3 mt-4 mb-1.5 scroll-m-20 text-base font-semibold first:mt-0 last:mb-0",
        className,
      )}
      {...props}
    />
  ),
  h4: ({node: _node, className, ...props}) => (
    <h4
      className={cn(
        "aui-md-h4 mt-3.5 mb-1 scroll-m-20 text-base font-medium first:mt-0 last:mb-0",
        className,
      )}
      {...props}
    />
  ),
  h5: ({node: _node, className, ...props}) => (
    <h5
      className={cn("aui-md-h5 mt-3 mb-1 text-sm font-semibold first:mt-0 last:mb-0", className)}
      {...props}
    />
  ),
  h6: ({node: _node, className, ...props}) => (
    <h6
      className={cn("aui-md-h6 mt-3 mb-1 text-sm font-medium first:mt-0 last:mb-0", className)}
      {...props}
    />
  ),
  p: ({node: _node, className, ...props}) => (
    <p className={cn("aui-md-p my-3 leading-relaxed first:mt-0 last:mb-0", className)} {...props} />
  ),
  a: ({node: _node, className, ...props}) => (
    <a
      className={cn(
        "aui-md-a text-primary hover:text-primary/80 underline decoration-primary/40 hover:decoration-primary underline-offset-3 transition-colors",
        className,
      )}
      {...props}
    />
  ),
  blockquote: ({node: _node, className, ...props}) => (
    <blockquote
      className={cn(
        "aui-md-blockquote border-muted-foreground/30 text-muted-foreground my-3 border-s-2 ps-4",
        className,
      )}
      {...props}
    />
  ),
  ul: ({node: _node, className, ...props}) => (
    <ul
      className={cn("aui-md-ul marker:text-muted-foreground my-3 ms-5 list-disc [&>li]:mt-1", className)}
      {...props}
    />
  ),
  ol: ({node: _node, className, ...props}) => (
    <ol
      className={cn("aui-md-ol marker:text-muted-foreground my-3 ms-5 list-decimal [&>li]:mt-1", className)}
      {...props}
    />
  ),
  hr: ({node: _node, className, ...props}) => (
    <hr className={cn("aui-md-hr border-muted-foreground/20 my-3", className)} {...props} />
  ),
  table: ({node: _node, ...props}) => <MarkdownTable {...props} />,
  th: ({node: _node, className, children, ...props}) => (
    <th
      className={cn(
        "aui-md-th bg-muted px-3 py-1.5 text-start font-medium first:rounded-ss-lg last:rounded-se-lg [[align=center]]:text-center [[align=right]]:text-right",
        className,
      )}
      {...props}
    >
      {children}
      <TableColumnHandle />
      <TableRowHandle />
    </th>
  ),
  td: ({node: _node, className, children, ...props}) => (
    <td
      className={cn(
        "aui-md-td border-muted-foreground/20 border-s border-b px-3 py-1.5 text-start last:border-e [[align=center]]:text-center [[align=right]]:text-right",
        className,
      )}
      {...props}
    >
      {children}
      <TableRowHandle />
    </td>
  ),
  tr: ({node: _node, className, ...props}) => (
    <tr
      className={cn(
        "aui-md-tr m-0 border-b p-0 first:border-t [&:last-child>td:first-child]:rounded-es-lg [&:last-child>td:last-child]:rounded-ee-lg",
        className,
      )}
      {...props}
    />
  ),
  li: ({node: _node, className, ...props}) => (
    <li className={cn("aui-md-li leading-relaxed", className)} {...props} />
  ),
  strong: ({node: _node, className, ...props}) => (
    <strong className={cn("aui-md-strong font-semibold", className)} {...props} />
  ),
  sup: ({node: _node, className, ...props}) => (
    <sup className={cn("aui-md-sup [&>a]:text-xs [&>a]:no-underline", className)} {...props} />
  ),
} satisfies Components
