package gpurender

import (
	"os"
	"strconv"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
)

// Enhanced artistic choices, not retail constants (GPU design §23.5).
//
// The spray's energy was cut to three tenths of its first tuning (particle
// 0.06, cluster 0.7, glow 0.45 over octave weights of 0.65/0.5) after a
// play-test found it washing a shipyard and its hulls white; the light it adds
// to a factory scene measured 37 percent of the first tuning's, and it reads
// as a soft green tint on what it builds. The glow gain is set against the
// current octave weights (glow.go): 0.55 × 0.16 against the first 0.65 × 0.45.
// The nanolathe family strength scales all three (§19.4).
const (
	nanoClusterReach   = 24
	nanoLightRadius    = 80
	nanoParticleEnergy = 0.018
	nanoClusterEnergy  = 0.21
	nanoGlowGain       = 0.16
)

type nanoLightCluster struct {
	light battleLight
	count int
}

// nanoGlowQuadBudget caps the glow quads a frame's spray appends. Every admitted
// particle used to append one (glowNano), so a mass construction frame with a
// hundred thousand particles handed the device four hundred thousand vertices
// and as many saturating fills for a few lit pixels: the measured frames moved
// from 5ms to 50-130ms on exactly the frames whose glow quads reached 120k.
// Above it the layer samples every stride-th particle instead, spreading the
// drop over the field rather than cutting it short in screen order, and lifts
// each kept quad's gain by the stride (capped) so the spray keeps its weight.
// NL_NANO_GLOW_MAX overrides the budget, 0 keeps every particle.
const nanoGlowQuadDefault = 12000

var nanoGlowQuadBudget = func() int {
	v := os.Getenv("NL_NANO_GLOW_MAX")
	if v == "" {
		return nanoGlowQuadDefault
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return nanoGlowQuadDefault
	}
	return n
}()

func nanoScale(f drawlist.Fill) float32 {
	if f.LightingScale > 0 {
		return f.LightingScale
	}
	return 1
}

// Only a particle whose core intersects the recorded viewport may emit.
// The producer already admitted its committed world position through LOS.
func (r *Renderer) nanoInView(f drawlist.Fill) bool {
	clip := f.Clip
	if clip.W <= 0 || clip.H <= 0 {
		clip = drawlist.Rect{W: int32(r.clipW()), H: int32(r.clipH())}
	}
	return f.Rect.W > 0 && f.Rect.H > 0 && f.Rect.X+f.Rect.W > clip.X && f.Rect.Y+f.Rect.H > clip.Y && f.Rect.X < clip.X+clip.W && f.Rect.Y < clip.Y+clip.H
}

// prepareNanoLighting groups the spray in physical space, with fixed scratch
// storage. A group follows its particles' mean position, preserving camera
// translation and recording scale without screen-grid snapping. Broad illumination
// uses the mean palette ramp: the looping shimmer stays on the tiny particle
// cores and their glow, instead of flashing the entire factory (GPU design §23.5).
func (r *Renderer) prepareNanoLighting(list *drawlist.List) {
	l := &r.lighting
	l.nanoCount, l.nanoParticles, l.nanoPhase = 0, 0, 0
	l.nanoStride = 1
	family := r.nanoFamilyScale()
	if family <= 0 {
		return
	}
	particleEnergy, clusterEnergy := nanoParticleEnergy*family, nanoClusterEnergy*family
	color := nanoLightColor(&r.displayPalette)
	list.VisitNanoSources(func(f drawlist.Fill) {
		if f.NanoSubmerged || !r.nanoInView(f) {
			return
		}
		l.nanoParticles++
		scale := nanoScale(f)
		pos := [3]float32{float32(f.Rect.X), float32(f.Rect.Y) + f.WorldHeight*0.5, f.WorldHeight}
		at := -1
		nearest := float32(nanoClusterReach*nanoClusterReach) * scale * scale
		for i := 0; i < l.nanoCount; i++ {
			p := l.nano[i].light.position
			dx, dy, dh := p[0]-pos[0], p[1]-pos[1], p[2]-pos[2]
			d2 := dx*dx + dy*dy + dh*dh
			if d2 < nearest {
				at, nearest = i, d2
			}
		}
		if at < 0 {
			if l.nanoCount == len(l.nano) {
				return
			}
			at = l.nanoCount
			l.nanoCount++
			l.nano[at] = nanoLightCluster{light: battleLight{radius: nanoLightRadius * scale, kind: lightNano}}
		}
		particleColor := color
		if f.NanoTeam {
			for j := range particleColor {
				particleColor[j] = float32(r.displayPalette[f.Index][j]) / 255
			}
		}
		group := &l.nano[at]
		group.count++
		for j := range pos {
			group.light.position[j] += (pos[j] - group.light.position[j]) / float32(group.count)
			group.light.color[j] += particleColor[j] * particleEnergy
		}
	})
	if nanoGlowQuadBudget > 0 && l.nanoParticles > nanoGlowQuadBudget {
		l.nanoStride = (l.nanoParticles + nanoGlowQuadBudget - 1) / nanoGlowQuadBudget
	}
	for i := 0; i < l.nanoCount; i++ {
		light := l.nano[i].light
		peak := lightPower(light)
		if peak == 0 {
			continue
		}
		if peak > clusterEnergy {
			for j := range light.color {
				light.color[j] *= clusterEnergy / peak
			}
		}
		l.add(light)
	}
}

// nanoLightColor averages the displayed seven-entry nano ramp [03 §5.5].
// This is an Enhanced emission policy, not a change to the recorded palette
// index. Sampling the palette each gather also honors palette updates without
// retained time, source identities or illumination surviving expired particles.
func nanoLightColor(pal *[256][4]byte) (color [3]float32) {
	for index := 0xa1; index <= 0xa7; index++ {
		for j := range color {
			color[j] += float32(pal[index][j]) / (255 * 7)
		}
	}
	return color
}

// glowNano widens the emission footprint around the existing two-pixel core.
// The existing blur and fog composite soften it; the particle draw is untouched.
func (r *Renderer) glowNano(f drawlist.Fill) {
	family := r.nanoFamilyScale()
	if family <= 0 || f.NanoSubmerged || !r.glowActive() || !r.nanoInView(f) {
		return
	}
	stride := r.lighting.nanoStride
	if stride > 1 {
		// Keep one particle in every stride, in admission order, so the kept
		// quads stay spread across the field instead of all arriving before
		// the budget ran out.
		if r.lighting.nanoPhase++; r.lighting.nanoPhase < stride {
			return
		}
		r.lighting.nanoPhase = 0
	}
	gain := float32(1)
	if stride > 4 {
		gain = 4
	} else if stride > 1 {
		gain = float32(stride)
	}
	q := r.glowNanoPacket(f, gain)
	q.submit(&r.glow, [4]*ebiten.Image{1: r.tables.atlas})
}
