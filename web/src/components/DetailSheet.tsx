import { Sheet, SheetContent, SheetHeader } from '@cyber/ui'

/**
 * The right-side detail sheet frame the library pages share: full-height
 * column, `sm:max-w-2xl/3xl/4xl`, and a bordered header (eyebrow row, title,
 * meta strip) over a scrolling body. What goes in the header and body stays
 * caller-owned — this is only the frame, so the Vulns and Reports sheets
 * cannot drift into different paddings or shadow levels.
 */
export function DetailSheet({
  open,
  onOpenChange,
  header,
  size = '3xl',
  children,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Rendered inside the standard bordered header; omit for a headerless sheet. */
  header?: React.ReactNode
  /** 4xl 是报告预览的阅读面：正文 + 左目录两栏需要比 3xl 更宽。 */
  size?: '2xl' | '3xl' | '4xl'
  children: React.ReactNode
}) {
  const width = size === '4xl' ? 'sm:max-w-4xl' : size === '3xl' ? 'sm:max-w-3xl' : 'sm:max-w-2xl'
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className={`flex w-full flex-col gap-0 p-0 ${width}`}>
        {header && (
          <SheetHeader className="shrink-0 space-y-2 border-b border-hairline px-5 py-4 pr-12 text-left">
            {header}
          </SheetHeader>
        )}
        {children}
      </SheetContent>
    </Sheet>
  )
}
