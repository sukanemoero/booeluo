// Package relationships computes bounded, versioned local image evidence.
// None of these visual signals is a storage identity or a deletion policy.
package relationships

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"math/bits"
	"strconv"
)

const Algorithm="oriented-rgba64-grid-dhash-v1"
const grid=16
const MaxPatches=10

type Patch struct {
	// Coordinates are normalized to 0..1000 in the oriented original.
	X,Y,W,H int
	Hash string
	RGB []byte
}
type Fingerprint struct {
	Algorithm string
	Width,Height int
	PixelSHA256 string
	Patches []Patch
}

func (f Fingerprint) Validate()error{
	if f.Algorithm!=Algorithm||f.Width<1||f.Height<1||len(f.Patches)<1||len(f.Patches)>MaxPatches{return fmt.Errorf("invalid fingerprint")}
	d,err:=hex.DecodeString(f.PixelSHA256);if err!=nil||len(d)!=32{return fmt.Errorf("invalid pixel digest")}
	for i,p:=range f.Patches{
		if p.X<0||p.Y<0||p.W<1||p.H<1||p.X+p.W>1000||p.Y+p.H>1000||len(p.Hash)!=16||len(p.RGB)!=grid*grid*3{return fmt.Errorf("invalid fingerprint patch")}
		if _,err:=strconv.ParseUint(p.Hash,16,64);err!=nil{return err}
		if i==0&&(p.X!=0||p.Y!=0||p.W!=1000||p.H!=1000){return fmt.Errorf("missing full patch")}
	}
	return nil
}

// Compute is called only in the already resource-bounded decoder child.
// Color is straight NRGBA64 in the decoder's color interpretation. RGB of
// fully transparent pixels is zeroed; sample comparison composites on white.
func Compute(m image.Image)Fingerprint{
	b:=m.Bounds();w,h:=b.Dx(),b.Dy()
	f:=Fingerprint{Algorithm:Algorithm,Width:w,Height:h}
	digest:=sha256.New()
	var header [16]byte
	binary.BigEndian.PutUint64(header[:8],uint64(w));binary.BigEndian.PutUint64(header[8:],uint64(h));digest.Write(header[:])
	row:=make([]byte,w*8)
	for y:=0;y<h;y++{
		for x:=0;x<w;x++{
			c:=color.NRGBA64Model.Convert(m.At(b.Min.X+x,b.Min.Y+y)).(color.NRGBA64)
			if c.A==0{c.R,c.G,c.B=0,0,0}
			i:=x*8;binary.BigEndian.PutUint16(row[i:],c.R);binary.BigEndian.PutUint16(row[i+2:],c.G);binary.BigEndian.PutUint16(row[i+4:],c.B);binary.BigEndian.PutUint16(row[i+6:],c.A)
		}
		digest.Write(row)
	}
	f.PixelSHA256=hex.EncodeToString(digest.Sum(nil))
	f.Patches=append(f.Patches,sample(m,0,0,1000,1000))
	if w>=32&&h>=32{for _,y:=range []int{0,250,500}{for _,x:=range []int{0,250,500}{f.Patches=append(f.Patches,sample(m,x,y,500,500))}}}
	return f
}

func sample(m image.Image,x,y,w,h int)Patch{
	p:=Patch{X:x,Y:y,W:w,H:h,RGB:make([]byte,grid*grid*3)}
	b:=m.Bounds()
	// Four fixed interior samples per cell: bounded even on huge originals.
	for gy:=0;gy<grid;gy++{for gx:=0;gx<grid;gx++{
		var sums [3]uint64
		for sy:=0;sy<2;sy++{for sx:=0;sx<2;sx++{
			px:=b.Min.X+(x*4*grid+w*(4*gx+2*sx+1))*b.Dx()/(4000*grid)
			py:=b.Min.Y+(y*4*grid+h*(4*gy+2*sy+1))*b.Dy()/(4000*grid)
			c:=color.NRGBA64Model.Convert(m.At(min(px,b.Max.X-1),min(py,b.Max.Y-1))).(color.NRGBA64)
			for i,v:=range []uint16{c.R,c.G,c.B}{sums[i]+=(uint64(v)*uint64(c.A)+65535*uint64(65535-c.A))/65535}
		}}
		for i:=0;i<3;i++{p.RGB[(gy*grid+gx)*3+i]=byte(sums[i]/(4*257))}
	}}
	luma:=func(x,y int)int{i:=(y*grid+x)*3;return 299*int(p.RGB[i])+587*int(p.RGB[i+1])+114*int(p.RGB[i+2])}
	var hash uint64
	for y:=0;y<8;y++{for x:=0;x<8;x++{hash<<=1;if luma(x*15/8,y*2)>luma((x+1)*15/8,y*2){hash|=1}}}
	p.Hash=fmt.Sprintf("%016x",hash)
	return p
}

func (f Fingerprint) Bands()[]string{
	seen:=map[string]bool{};var out []string
	for _,p:=range f.Patches{for i:=0;i<4;i++{s:=fmt.Sprintf("%d:%s",i,p.Hash[i*4:i*4+4]);if !seen[s]{seen[s]=true;out=append(out,s)}}}
	return out
}

type Evidence struct {
	Relation string `json:"relation"`
	Directed bool `json:"directed"`
	Reverse bool `json:"-"`
	Hamming int `json:"hamming_distance"`
	MeanAbs float64 `json:"mean_absolute_rgb_error"`
	PixelEqual bool `json:"pixel_equal"`
	Crop *[4]int `json:"crop_rect_per_mille,omitempty"`
}
func compare(a,b Patch)(int,float64){
	x,_:=strconv.ParseUint(a.Hash,16,64);y,_:=strconv.ParseUint(b.Hash,16,64)
	sum:=0;for i,v:=range a.RGB{d:=int(v)-int(b.RGB[i]);if d<0{d=-d};sum+=d}
	return bits.OnesCount64(x^y),float64(sum)/float64(len(a.RGB))
}
func informative(p Patch)bool{
	lo,hi:=255,0;for i:=0;i<len(p.RGB);i+=3{v:=(299*int(p.RGB[i])+587*int(p.RGB[i+1])+114*int(p.RGB[i+2]))/1000;lo=min(lo,v);hi=max(hi,v)}
	return hi-lo>=32
}
func sameAspect(a,b Fingerprint)bool{
	x,y:=int64(a.Width)*int64(b.Height),int64(b.Width)*int64(a.Height)
	return (max(x,y)-min(x,y))*100<=max(x,y)*3
}

// Compare proposes candidates only. The provisional grid thresholds are not
// calibrated and are never interpreted as probability or source direction.
func Compare(a,b Fingerprint,mediaA,mediaB string)[]Evidence{
	d,e:=compare(a.Patches[0],b.Patches[0])
	base:=Evidence{Hamming:d,MeanAbs:e,PixelEqual:a.PixelSHA256==b.PixelSHA256}
	var out []Evidence
	add:=func(rel string){v:=base;v.Relation=rel;out=append(out,v)}
	if base.PixelEqual{
		add("PIXEL_EQUIVALENT");if mediaA!=mediaB{add("FORMAT_VARIANT_OF")}else{add("METADATA_VARIANT_OF")};return out
	}
	if d<=6&&e<=12&&informative(a.Patches[0])&&informative(b.Patches[0])&&sameAspect(a,b){
		if a.Width!=b.Width||a.Height!=b.Height{add("RESOLUTION_VARIANT_OF")}else{add("COMPRESSION_VARIANT_OF")}
		if mediaA!=mediaB{add("FORMAT_VARIANT_OF")};return out
	}
	crop:=func(full Fingerprint,large Fingerprint,reverse bool){
		if full.Width>=large.Width||full.Height>=large.Height||!informative(full.Patches[0]){return}
		for _,p:=range large.Patches[1:]{
			d,e:=compare(full.Patches[0],p)
			if d<=4&&e<=8&&informative(p){rect:=[4]int{p.X,p.Y,p.W,p.H};out=append(out,Evidence{Relation:"CROP_OF",Directed:true,Reverse:reverse,Hamming:d,MeanAbs:e,Crop:&rect});return}
		}
	}
	crop(a,b,false);crop(b,a,true)
	if len(out)==0&&d<=12&&e<=24&&informative(a.Patches[0])&&informative(b.Patches[0]){add("SIMILAR_VISUAL")}
	return out
}
