import { useEffect, useRef } from "react"

/** Selected preview A: one pair of confetti cannons, mounted only after the site has been committed. */
export function SiteSuccessCelebration() {
  const canvas=useRef<HTMLCanvasElement>(null)
  useEffect(()=>{
    const el=canvas.current, reduced=matchMedia("(prefers-reduced-motion: reduce)")
    if(!el||reduced.matches)return
    const context=el.getContext("2d")
    if(!context)return
    const {width,height}=el.getBoundingClientRect(),ratio=Math.min(devicePixelRatio||1,2)
    const horizontal=width/1056,vertical=height/474
    el.width=width*ratio;el.height=height*ratio;context.scale(ratio,ratio)
    const colors=["#7c6cff","#35ba00","#ffd36a","#ff8db8","#85caff"]
    const particles=Array.from({length:width<500?100:160},(_,i)=>{
      const side=i%2===0?-1:1
      return {x:side===-1?width*.06:width*.94,y:height*.72,vx:-side*(130+Math.random()*130)*horizontal,vy:-(190+Math.random()*180)*vertical,
        size:4+Math.random()*5,angle:Math.random()*Math.PI*2,spin:(Math.random()-.5)*5,phase:Math.random()*Math.PI*2,color:colors[i%colors.length],delay:Math.random()*.12}
    })
    let frame=0,stopped=false
    const start=performance.now(),duration=3200
    const stop=()=>{stopped=true;cancelAnimationFrame(frame);context.clearRect(0,0,width,height)}
    const visibility=()=>{if(document.hidden)stop()}
    const preference=()=>{if(reduced.matches)stop()}
    const draw=(now:number)=>{
      if(stopped)return
      const elapsed=now-start,t=elapsed/1000
      context.clearRect(0,0,width,height)
      for(const particle of particles){
        const age=t-particle.delay
        if(age<0)continue
        const x=particle.x+particle.vx*age+Math.sin(age*2+particle.phase)*age*8*horizontal
        const y=particle.y+particle.vy*age+.5*155*vertical*age*age
        context.save();context.translate(x,y);context.rotate(particle.angle+particle.spin*age)
        context.globalAlpha=Math.max(0,Math.min(1,(duration-elapsed)/700))*Math.min(1,age*8)
        context.fillStyle=particle.color
        context.scale(1,Math.cos(age*5+particle.phase)*.6+.4)
        context.fillRect(-particle.size/2,-particle.size*.3,particle.size,particle.size*.6)
        context.restore()
      }
      if(elapsed<duration)frame=requestAnimationFrame(draw)
      else stop()
    }
    document.addEventListener("visibilitychange",visibility)
    window.addEventListener("resize",stop)
    reduced.addEventListener("change",preference)
    frame=requestAnimationFrame(draw)
    return()=>{stop();document.removeEventListener("visibilitychange",visibility);window.removeEventListener("resize",stop);reduced.removeEventListener("change",preference)}
  },[])
  return <canvas ref={canvas} className="site-success-celebration" aria-hidden="true"/>
}
