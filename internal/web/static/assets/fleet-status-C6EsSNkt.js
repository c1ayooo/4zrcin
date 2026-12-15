import{c as a}from"./index-BoXGLeKn.js";import{p as s,P as t,i as e}from"./decider-CAZTIm_I.js";
/**
 * @license lucide-react v0.513.0 - ISC
 *
 * This source code is licensed under the ISC license.
 * See the LICENSE file in the root directory of this source tree.
 */const n=a("circle-dashed",[["path",{d:"M10.1 2.182a10 10 0 0 1 3.8 0",key:"5ilxe3"}],["path",{d:"M13.9 21.818a10 10 0 0 1-3.8 0",key:"11zvb9"}],["path",{d:"M17.609 3.721a10 10 0 0 1 2.69 2.7",key:"1iw5b2"}],["path",{d:"M2.182 13.9a10 10 0 0 1 0-3.8",key:"c0bmvh"}],["path",{d:"M20.279 17.609a10 10 0 0 1-2.7 2.69",key:"1ruxm7"}],["path",{d:"M21.818 10.1a10 10 0 0 1 0 3.8",key:"qkgqxc"}],["path",{d:"M3.721 6.391a10 10 0 0 1 2.7-2.69",key:"1mcia2"}],["path",{d:"M6.391 20.279a10 10 0 0 1-2.69-2.7",key:"1fvljs"}]]);function r(a){const n=s(a.decider),r=a.runs?.running??0,d=a.running?.length??0,l=Math.max(r,d);return"paused"===n?{status:"warning",label:t.paused,runs:r,tasks:d}:l>0?{status:"running",label:e(n)?t[n]??n:`在跑 ${l}`,runs:r,tasks:d}:"blocked"===n?{status:"error",label:t.blocked,runs:r,tasks:d}:"loading"===n?{status:"pending",label:t.loading,runs:r,tasks:d}:e(n)?{status:"running",label:t[n]??n,runs:r,tasks:d}:{status:"idle",label:t.idle,runs:r,tasks:d}}export{n as C,r as f};
