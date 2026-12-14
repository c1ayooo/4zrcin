// 登录转场的触发与节流（UI 规范 §11.3 的唯一动效例外）。
//
// 登录是控制台的会话边界，不是一次页面内导航，触发信号按优先级排三条：
// 1. 一次性 URL 参数 —— 外壳在表单登录成功的回跳地址上附 ?welcome=1，
//    读后即用 replaceState 清掉（外壳设 Referrer-Policy: no-referrer，来路不可靠）；
// 2. 显式标记 —— SPA 在 401 跳去 /login 前写入的 sessionStorage 标记；
// 3. 来路兜底 —— document.referrer 指向 /login（无 no-referrer 的环境）。
//
// 每个浏览器会话只播一次：跳过与播完都写 played 标记，刷新与二次导航不再播。

const RETURN_KEY = 'zrcin:welcome-return'
const PLAYED_KEY = 'zrcin:welcome-played'

/** SPA 跳去 /login 前调用：登录成功回来后播一次转场。 */
export function markWelcomeReturn(): void {
  try {
    sessionStorage.setItem(RETURN_KEY, '1')
  } catch {
    // 存储不可用（隐私模式等）只影响转场，不影响登录本身
  }
}

/**
 * 读取触发信号，整个页面生命周期只放行一次：URL 参数与显式标记读后即清除；
 * 来路信号（referrer）无法清除，所以用进程内闩锁兜底 —— 无论信号来自哪条，
 * 二次调用都返回 false（StrictMode 双渲染、二次导航都不能重播）。
 */
let consumed = false
export function consumeWelcomeReturn(): boolean {
  if (consumed) return false
  consumed = true
  // 表单登录成功的回跳：外壳在 Location 上带 ?welcome=1。清参数时保留
  // 原有 query 与 hash（?view= / ?tab= / #…），避免刷新重新触发。
  try {
    const params = new URLSearchParams(window.location.search)
    if (params.get('welcome') === '1') {
      params.delete('welcome')
      const qs = params.toString()
      window.history.replaceState(
        null,
        '',
        `${window.location.pathname}${qs ? `?${qs}` : ''}${window.location.hash}`,
      )
      return true
    }
  } catch {
    // 无 window（测试/SSR）或 replaceState 失败：继续看其余信号
  }
  try {
    if (sessionStorage.getItem(RETURN_KEY) === '1') {
      sessionStorage.removeItem(RETURN_KEY)
      return true
    }
  } catch {
    return false
  }
  try {
    return new URL(document.referrer).pathname === '/login'
  } catch {
    return false
  }
}

export function welcomePlayed(): boolean {
  try {
    return sessionStorage.getItem(PLAYED_KEY) === '1'
  } catch {
    return true
  }
}

export function markWelcomePlayed(): void {
  try {
    sessionStorage.setItem(PLAYED_KEY, '1')
  } catch {
    // 同上：不播只是少了过渡，登录与页面照常
  }
}
