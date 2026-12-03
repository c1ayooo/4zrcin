import{c as e}from"./prefetch-Dy4kNR0Q.js";import{r as t}from"./index-CTBEglqV.js";
/**
 * @license lucide-react v0.513.0 - ISC
 *
 * This source code is licensed under the ISC license.
 * See the LICENSE file in the root directory of this source tree.
 */const r=e("ban",[["circle",{cx:"12",cy:"12",r:"10",key:"1mglay"}],["path",{d:"m4.9 4.9 14.2 14.2",key:"1m5liu"}]]),c=e("copy",[["rect",{width:"14",height:"14",x:"8",y:"8",rx:"2",ry:"2",key:"17jyea"}],["path",{d:"M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2",key:"zix9uf"}]]);function a(e=1500){const[r,c]=t.useState(null),a=t.useRef(null),u=t.useCallback(()=>{null!==a.current&&(clearTimeout(a.current),a.current=null)},[]);t.useEffect(()=>u,[u]);return{feedback:r,copy:t.useCallback(async(t,r)=>{u();try{await navigator.clipboard.writeText(t)}catch{return c({key:r,status:"failed"}),!1}return c({key:r,status:"ok"}),a.current=setTimeout(()=>{c(e=>e?.key===r&&"ok"===e.status?null:e),a.current=null},e),!0},[u,e]),clear:u}}export{r as B,c as C,a as u};
