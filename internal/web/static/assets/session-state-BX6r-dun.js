import{c as e,r,N as t,J as n}from"./index-DCJiHAIK.js";
/**
 * @license lucide-react v0.513.0 - ISC
 *
 * This source code is licensed under the ISC license.
 * See the LICENSE file in the root directory of this source tree.
 */const a=e("wrench",[["path",{d:"M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z",key:"cbrjhi"}]]);function o(e,r){return null===r?null===e:Array.isArray(r)?Array.isArray(e)&&e.every(e=>"string"==typeof e):"object"==typeof r?!!e&&"object"==typeof e&&!Array.isArray(e)&&Object.entries(r).every(([r,t])=>o(e[r],t)):typeof e==typeof r}function s(e,a){const s="undefined"==typeof window?"":`draft:${window.location.pathname}`,[c,i]=r.useState(()=>{const r=t(s,e);return void 0!==r&&o(r,a)?r:a}),y=r.useRef(c);return[c,r.useCallback(r=>{const t="function"==typeof r?r(y.current):r;y.current=t,n(s,e,t),i(t)},[s,e])]}export{a as W,s as u};
