import{c as e,r as t}from"./index-CX2vPTqN.js";
/**
 * @license lucide-react v0.513.0 - ISC
 *
 * This source code is licensed under the ISC license.
 * See the LICENSE file in the root directory of this source tree.
 */const r=e("copy",[["rect",{width:"14",height:"14",x:"8",y:"8",rx:"2",ry:"2",key:"17jyea"}],["path",{d:"M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2",key:"zix9uf"}]]);function u(e=1500){const[r,u]=t.useState(null),a=t.useRef(null),c=t.useCallback(()=>{null!==a.current&&(clearTimeout(a.current),a.current=null)},[]);t.useEffect(()=>c,[c]);return{feedback:r,copy:t.useCallback(async(t,r)=>{c();try{await navigator.clipboard.writeText(t)}catch{return u({key:r,status:"failed"}),!1}return u({key:r,status:"ok"}),a.current=setTimeout(()=>{u(e=>e?.key===r&&"ok"===e.status?null:e),a.current=null},e),!0},[c,e]),clear:c}}export{r as C,u};
