import ChatMediaInputPanel, { type ChatMediaInputPanelProps } from './ChatMediaInputPanel'

/** Image-only wrapper kept for existing imports. */
export default function ChatVisionImagePanel(props: Omit<ChatMediaInputPanelProps, 'kind'>) {
  return <ChatMediaInputPanel {...props} kind="image" />
}
