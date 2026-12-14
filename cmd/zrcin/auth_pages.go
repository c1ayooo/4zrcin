package main

// 4z fork-owned. The server-rendered login and first-boot pages. The gate in
// auth.go calls renderLogin; the account endpoints in auth_accounts.go call
// renderSetup.

import (
	"html"
	"strings"
)

// authCSS 是登录与初始化页共用的内联样式。取值全部来自控制台唯一调色板
// （web/src/app.css 的 dark token），登录页固定暗色：控制台默认 dark，且
// 服务端页面读不到操作员的 localStorage 主题选择。页面自身不引入第二套变量
// 体系，只允许照抄值；动效仅 Logo 入场与 120ms 颜色过渡（后者与控制台一致）。
const authCSS = `:root{
--background:#05070a;--surface-2:#080c12;--border:#1a2331;--hairline:#111823;--input:#222f3f;
--ink-1:#d8e0ea;--ink-2:#97a3b2;--ink-3:#6f7b8a;
--primary:#ffc46b;--primary-solid:#ffc46b;--primary-solid-hover:#ffd79b}
*{box-sizing:border-box}
html,body{height:100%}
body{margin:0;min-height:100dvh;display:grid;place-items:center;padding:16px 0;
/* 中性色调渐隐：中心略亮于边缘，避免纯色大面留白；不引入任何装饰色 */
background:radial-gradient(720px 480px at 50% 38%,color-mix(in oklab,var(--surface-2) 55%,transparent),transparent 70%),var(--background);
color:var(--ink-1);
font:15px/1.55 "Inter","MiSans","PingFang SC","Microsoft YaHei","Noto Sans SC",system-ui,sans-serif}
.stage{position:relative;width:376px;max-width:calc(100vw - 32px)}
.card{position:relative;border:1px solid var(--border);border-radius:4px;background:var(--surface-2);
padding:28px 28px 26px;box-shadow:0 1px 2px rgb(0 0 0/.3),0 12px 40px rgb(0 0 0/.35)}
/* 品牌切角角标：与控制台侧栏品牌区同一套几何语言 */
.notch{position:absolute;left:-1px;top:-1px;width:22px;height:22px;background:var(--primary);
border-radius:4px 0 0 0;clip-path:polygon(0 0,100% 0,100% calc(100% - 8px),calc(100% - 8px) 100%,0 100%)}
.head{display:flex;align-items:center;gap:12px;padding-bottom:18px;border-bottom:1px solid var(--hairline);margin-bottom:20px}
/* 与控制台同一个字标文件、同一种 mask 着色：登录页的强调色是橙，字标就随它橙。 */
.head .wordmark{display:block;width:50px;height:30px;background-color:var(--primary);
-webkit-mask:url('/static/zrcin-wordmark.svg') center/contain no-repeat;
mask:url('/static/zrcin-wordmark.svg') center/contain no-repeat;
animation:brand-in 640ms cubic-bezier(.22,1,.36,1) both}
.eyebrow{font-size:12px;line-height:17px;font-weight:500;letter-spacing:.08em;color:var(--ink-3)}
@keyframes brand-in{from{opacity:0;transform:translateY(-6px) scale(.97)}to{opacity:1;transform:none}}
@media (prefers-reduced-motion:reduce){.head .wordmark{animation:none}}
.field{margin-bottom:16px}
label{display:block;font-size:12px;line-height:17px;font-weight:500;letter-spacing:.03em;color:var(--ink-3);margin-bottom:7px}
input{width:100%;height:36px;padding:0 12px;border-radius:2px;border:1px solid var(--input);
background:var(--background);color:var(--ink-1);font:inherit;outline:none;
transition:border-color 120ms ease,box-shadow 120ms ease}
input::placeholder{color:var(--ink-3)}
input:focus{border-color:var(--primary);box-shadow:0 0 0 2px color-mix(in oklab,var(--primary) 35%,transparent)}
button{margin-top:20px;width:100%;height:36px;border:0;border-radius:2px;background:var(--primary-solid);
color:#1f1403;font:inherit;font-size:14px;font-weight:600;letter-spacing:.02em;cursor:pointer;
transition:background-color 120ms ease}
button:hover{background:var(--primary-solid-hover)}
button:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.err{margin-top:14px;border:1px solid color-mix(in oklab,#e5484d 30%,transparent);
background:color-mix(in oklab,#e5484d 10%,transparent);border-radius:2px;padding:8px 10px;
color:#e5484d;font-size:12px;line-height:18px}
.hint{margin-top:16px;padding-top:14px;border-top:1px solid var(--hairline);
font-size:12px;line-height:18px;color:var(--ink-3)}
@media (max-width:480px){.card{padding:22px 20px 20px}}`

const loginHTML = `<!doctype html>
<html lang="zh-CN" class="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#05070a">
<title>4zrcin · 登录</title>
<link rel="icon" type="image/svg+xml" href="/static/zrcin-favicon.svg">
<style>` + authCSS + `</style></head><body>
<main class="stage">
<form class="card" method="post" action="/login">
  <span class="notch" aria-hidden="true"></span>
  <header class="head">
    <span class="wordmark" role="img" aria-label="4zrcin"></span>
    <span class="eyebrow">控制台</span>
  </header>
  <input type="hidden" name="next" value="{{next}}">
  <div class="field">
    <label for="username">用户名</label>
    <input id="username" name="username" type="text" autofocus autocomplete="username"
           placeholder="管理员用户名" required>
  </div>
  <div class="field">
    <label for="password">密码</label>
    <input id="password" name="password" type="password" autocomplete="current-password"
           placeholder="登录密码" required>
  </div>
  <button type="submit">进入</button>
  {{err}}
</form>
</main></body></html>`

// setupHTML is the first-boot initialization page. It exists only while the
// account store is empty; every route serves it exactly once in the instance's
// life, which is why it can ask for the password twice.
const setupHTML = `<!doctype html>
<html lang="zh-CN" class="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#05070a">
<title>4zrcin · 初始化</title>
<link rel="icon" type="image/svg+xml" href="/static/zrcin-favicon.svg">
<style>` + authCSS + `</style></head><body>
<main class="stage">
<form class="card" method="post" action="/setup">
  <span class="notch" aria-hidden="true"></span>
  <header class="head">
    <span class="wordmark" role="img" aria-label="4zrcin"></span>
    <span class="eyebrow">初始化</span>
  </header>
  <input type="hidden" name="next" value="{{next}}">
  <div class="field">
    <label for="username">用户名</label>
    <input id="username" name="username" type="text" autofocus autocomplete="username"
           placeholder="3–32 位字母、数字、下划线或连字符" required>
  </div>
  <div class="field">
    <label for="password">密码</label>
    <input id="password" name="password" type="password" autocomplete="new-password"
           placeholder="至少 8 位，含字母和数字" required>
  </div>
  <div class="field">
    <label for="confirm">确认密码</label>
    <input id="confirm" name="confirm" type="password" autocomplete="new-password"
           placeholder="再输入一次相同密码" required>
  </div>
  <button type="submit">创建并进入</button>
  {{err}}
  <div class="hint">此页面仅出现一次：提交后管理员账号即固定，本页永久关闭。</div>
</form>
</main></body></html>`

// renderLogin and renderSetup fill the placeholders; formatting the pages with
// Printf would mean escaping every percent in the CSS, which is how the first
// version broke.
//
// next is operator input from the URL/form and lands inside a value="…"
// attribute, so it is HTML-escaped. Without this a crafted /login?next= URL ran
// script on the console origin, where the session cookie already lives.
func renderLogin(next, errBlock string) string {
	return renderPage(loginHTML, next, errBlock)
}

func renderSetup(next, errBlock string) string {
	return renderPage(setupHTML, next, errBlock)
}

func renderPage(page, next, errBlock string) string {
	return strings.NewReplacer(
		"{{next}}", html.EscapeString(next),
		"{{err}}", errBlock,
	).Replace(page)
}
