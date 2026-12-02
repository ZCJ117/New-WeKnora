<template>
  <div class="login-backdrop" aria-hidden="true">
    <canvas ref="splineCanvasRef" class="login-backdrop__spline" />
    <canvas v-if="useConstellation" ref="constellationCanvasRef" class="login-backdrop__constellation" />
    <div class="login-backdrop__scrim" />
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

// Same 3D scene and fallback as the reference console login hero.
const SCENE_URL = 'https://prod.spline.design/Slk6b8kz3LRlKiyk/scene.splinecode'

interface ConstellationNode {
  x: number
  y: number
  vx: number
  vy: number
  radius: number
}

const NODE_COUNT = 70
const LINK_DISTANCE = 0.16

const splineCanvasRef = ref<HTMLCanvasElement | null>(null)
const constellationCanvasRef = ref<HTMLCanvasElement | null>(null)
const useConstellation = ref(false)

let splineApp: { dispose?: () => void } | null = null
let disposed = false

// Constellation fallback (shown when WebGL/Spline is unavailable).
let constellationFrame = 0
let constellationRunning = false
let constellationCleanup: (() => void) | null = null

async function loadSpline() {
  const canvas = splineCanvasRef.value
  if (!canvas) return
  try {
    const { Application } = await import('@splinetool/runtime')
    if (disposed) return
    const app = new Application(canvas)
    splineApp = app as unknown as { dispose?: () => void }
    await app.load(SCENE_URL)
  } catch (error) {
    console.warn('[WeKnora] Spline backdrop failed, falling back to constellation:', error)
    if (!disposed) {
      useConstellation.value = true
      await nextTick()
      startConstellation()
    }
  }
}

function startConstellation() {
  const canvas = constellationCanvasRef.value
  if (!canvas || constellationCleanup) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  const reduceMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
  const nodes: ConstellationNode[] = Array.from({ length: NODE_COUNT }, () => ({
    x: Math.random(),
    y: Math.random(),
    vx: (Math.random() - 0.5) * 0.0004,
    vy: (Math.random() - 0.5) * 0.0004,
    radius: 1 + Math.random() * 1.8,
  }))

  function resize() {
    const dpr = window.devicePixelRatio || 1
    canvas!.width = Math.floor(canvas!.clientWidth * dpr)
    canvas!.height = Math.floor(canvas!.clientHeight * dpr)
    ctx!.setTransform(dpr, 0, 0, dpr, 0, 0)
  }

  function draw() {
    const width = canvas!.clientWidth
    const height = canvas!.clientHeight
    ctx!.clearRect(0, 0, width, height)

    for (let i = 0; i < nodes.length; i += 1) {
      const a = nodes[i]
      for (let j = i + 1; j < nodes.length; j += 1) {
        const b = nodes[j]
        const distance = Math.hypot(a.x - b.x, a.y - b.y)
        if (distance < LINK_DISTANCE) {
          ctx!.strokeStyle = `hsla(119, 99%, 46%, ${0.18 * (1 - distance / LINK_DISTANCE)})`
          ctx!.lineWidth = 1
          ctx!.beginPath()
          ctx!.moveTo(a.x * width, a.y * height)
          ctx!.lineTo(b.x * width, b.y * height)
          ctx!.stroke()
        }
      }
    }

    for (const node of nodes) {
      ctx!.fillStyle = 'hsla(119, 99%, 46%, 0.55)'
      ctx!.beginPath()
      ctx!.arc(node.x * width, node.y * height, node.radius, 0, Math.PI * 2)
      ctx!.fill()
    }
  }

  function step() {
    if (!constellationRunning) return
    for (const node of nodes) {
      node.x += node.vx
      node.y += node.vy
      if (node.x < 0 || node.x > 1) node.vx *= -1
      if (node.y < 0 || node.y > 1) node.vy *= -1
    }
    draw()
    constellationFrame = window.requestAnimationFrame(step)
  }

  function onVisibility() {
    if (document.hidden) {
      constellationRunning = false
      window.cancelAnimationFrame(constellationFrame)
    } else if (!reduceMotion) {
      constellationRunning = true
      constellationFrame = window.requestAnimationFrame(step)
    }
  }

  resize()
  draw()
  constellationRunning = !reduceMotion
  if (constellationRunning) constellationFrame = window.requestAnimationFrame(step)

  window.addEventListener('resize', resize)
  document.addEventListener('visibilitychange', onVisibility)

  constellationCleanup = () => {
    constellationRunning = false
    window.cancelAnimationFrame(constellationFrame)
    window.removeEventListener('resize', resize)
    document.removeEventListener('visibilitychange', onVisibility)
  }
}

function stopConstellation() {
  constellationCleanup?.()
  constellationCleanup = null
}

onMounted(() => {
  void loadSpline()
})

onBeforeUnmount(() => {
  disposed = true
  try {
    splineApp?.dispose?.()
  } catch {
    // Spline runtime teardown is best-effort.
  }
  stopConstellation()
})
</script>

<style scoped lang="less">
.login-backdrop {
  position: absolute;
  inset: 0;
  overflow: hidden;
  pointer-events: none;
  z-index: 1;
  background: #141414;
  contain: strict;
}

.login-backdrop__spline,
.login-backdrop__constellation {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}

.login-backdrop__scrim {
  position: absolute;
  inset: 0;
  background: rgba(0, 0, 0, 0.3);
}
</style>
