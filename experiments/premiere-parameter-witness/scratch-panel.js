"use strict";
(() => {
  const {createScratchExercise}=require("./scratch-opacity.js");
  function wire(prefix, targetName) {
  const next=document.getElementById(prefix+"-next"), reset=document.getElementById(prefix+"-reset"),
    status=document.getElementById(prefix+"-status");
  let busy=false;
  const draw=v=>{
    next.disabled=busy || v.waiting;
    status.textContent=v.text+(v.source?" Source: "+v.source+".":"")+(v.scratch?" Scratch: "+v.scratch+".":"");
  };
  const exercise=createScratchExercise(require("premierepro"),draw,undefined,targetName);
  next.addEventListener("click",async()=>{
    if(busy)return;busy=true;next.disabled=true;let error;
    try{await exercise.next();}catch(e){error=e.message || "No result.";}
    finally{busy=false;draw(exercise.view());if(error)status.textContent=error+" "+status.textContent;}
  });
  reset.addEventListener("click",()=>exercise.reset());
  draw(exercise.view());
  }
  wire("scratch","opacity");
  wire("exposure","exposure");
})();
