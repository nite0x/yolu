import {useCallback, useState, type ComponentProps} from "react"
import {MessagePrimitive} from "@assistant-ui/react"
import {createPortal} from "react-dom"

// Keep React's portal target stable when the reader temporarily takes a
// distant message out of layout. Streaming updates still reach the same DOM.
export function RetainedMessageRoot({children, ...props}: ComponentProps<typeof MessagePrimitive.Root>) {
  const [body] = useState(() => {
    const element = document.createElement("div")
    element.style.display = "contents"
    return element
  })
  const mount = useCallback((slot: HTMLDivElement | null) => {
    if (slot) slot.append(body)
  }, [body])
  return <MessagePrimitive.Root {...props}>
    <div data-chat-body-slot="" style={{display: "contents"}} ref={mount} />
    {createPortal(children, body)}
  </MessagePrimitive.Root>
}
