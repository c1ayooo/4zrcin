import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { Button } from '@cyber/ui'
import { useIOAStream } from '@/lib/ioa-stream'
import { navigate } from '@/lib/navigation'
import { operatorInboxKeys, splitAddressingHeader } from '@/lib/commander-conversation'
import { markMessagesSeen, useSeenMessageIDs } from '@/lib/operator-seen'

/** One operator-facing IOA message as the alert needs it. */
interface AlertMessage {
  id: string
  text: string
}

function subscribeVisibility(changed: () => void) {
  document.addEventListener('visibilitychange', changed)
  return () => document.removeEventListener('visibilitychange', changed)
}

function tabVisible() {
  return !document.hidden
}

/** The conversation the alert leads to: the commander card on the 会话 page. */
const CONVERSATION = () => `${window.location.pathname}?view=runs&participant=commander`

/**
 * Operator unread alert over the IOA projection.
 *
 * IOA is the message store, so there is no ledger cursor or read receipt to
 * write. The "seen" marker is console-local (`lib/operator-seen`): the ids of
 * the messages addressed to the operator that the commander conversation on the
 * 会话 page has shown. This alert and that page's unread count read the same
 * set, so opening the conversation is what clears both; nothing is sent to the
 * server, and observing a message never claims it was read.
 */
export function OperatorAlerts({projectID}:{projectID:string}) {
  const [unread,setUnread]=useState<AlertMessage[]>([])
  const [dismissed,setDismissed]=useState(false)
  const [permission,setPermission]=useState(()=>typeof Notification==='undefined'?'unavailable':Notification.permission)
  const { data } = useIOAStream()
  const visible = useSyncExternalStore(subscribeVisibility, tabVisible)
  const seen=useSeenMessageIDs(projectID)
  const latestIDs=useRef<string[]>([])
  const notified=useRef('')
  const markRead=()=>{
    markMessagesSeen(projectID,latestIDs.current)
    setUnread([]);setDismissed(false)
  }
  useEffect(()=>{
    if (!data) return
    const shown=new Set(seen)
    const texts=new Map<string,string>()
    for(const message of data.messages ?? []){
      const id=(message.ioa_message_id || message.event_id || '').trim()
      if(id)texts.set(id, splitAddressingHeader(message.text ?? '').body)
    }
    const ids=operatorInboxKeys(data.messages, data.participants)
    const incoming: AlertMessage[] = []
    for(const id of ids){
      if(shown.has(id)) continue
      incoming.push({ id, text: (texts.get(id) ?? '').slice(0, 200) })
    }
    latestIDs.current = ids
    if (!incoming.length) {
      setUnread(current => current.length ? [] : current)
      return
    }
    setUnread(incoming)
    const latest = incoming.at(-1)!
    if (latest.id === notified.current) return
    notified.current = latest.id
    setDismissed(false)
    if (!visible && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
      const n = new Notification('4zrcin：收到发给操作员的消息', { body: latest.text.slice(0, 140), tag: `zrcin:${projectID}` })
      n.onclick = () => { window.focus(); navigate(CONVERSATION()); n.close() }
    }
  }, [data, seen, projectID, visible])
  useEffect(()=>{
    const decorate=()=>{const base=document.title.replace(/^\(\d+\) /,'');const next=unread.length?`(${unread.length}) ${base}`:base;if(document.title!==next)document.title=next}
    decorate();const observer=new MutationObserver(decorate);observer.observe(document.querySelector('title')??document.head,{childList:true,subtree:true,characterData:true})
    return()=>{observer.disconnect();document.title=document.title.replace(/^\(\d+\) /,'')}
  },[unread.length])
  if(!unread.length||dismissed)return null
  return <aside role="status" aria-live="polite" aria-atomic="true" className="zrcin-operator-alert fixed z-50 max-w-sm rounded-xl border border-primary/30 bg-card p-4 shadow-elevated">
    <p className="text-body font-medium">收到 {unread.length} 条发给操作员的消息</p><p className="my-2 line-clamp-3 whitespace-pre-wrap text-caption text-ink-3">{unread[unread.length-1]?.text}</p>
    <div className="flex flex-wrap gap-2"><Button size="xs" onClick={()=>{navigate(CONVERSATION());markRead()}}>打开对话</Button><Button size="xs" variant="ghost" aria-label="收起提醒，稍后仍可在会话页查看" onClick={()=>setDismissed(true)}>收起提醒</Button>
      {permission==='default'&&<Button size="xs" variant="ghost" onClick={()=>void Notification.requestPermission().then(setPermission)}>开启桌面提醒</Button>}
    </div>
  </aside>
}
