/** Radix Dialog 在测试 DOM shim 下开不了 portal：确认框按
 *  optional-tools-panel.test.ts 的 useConfirm stub 先例替换成 resolve(true)。
 *  「点击 = 已确认」由各测试自己的源码文案断言锁住代价说明；真实确认框的
 *  resolve 契约（Promise<boolean>、confirmLabel）由 ConfirmProvider 自身的
 *  行为保证，这里只替掉打开弹窗这一步。 */
export const confirmYesPlugin = {
  name: 'zrcin-test:confirm-yes',
  enforce: 'pre' as const,
  transform(_: unknown, id: string) {
    if (!id.endsWith('/packages/ui/src/confirm-dialog.tsx')) return
    return "export const useConfirm = () => (async () => true)\nexport const ConfirmProvider = ({ children }) => children\n"
  },
}
