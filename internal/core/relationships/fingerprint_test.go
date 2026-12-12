package relationships

import (
	"image"
	"image/color"
	"testing"
)

func TestExactPixelEvidenceIsNotStorageIdentity(t *testing.T) {
	m:=image.NewNRGBA(image.Rect(0,0,48,48))
	for y:=0;y<48;y++{for x:=0;x<48;x++{m.SetNRGBA(x,y,color.NRGBA{R:uint8(x*5),G:uint8(y*5),B:100,A:255})}}
	a,b:=Compute(m),Compute(m)
	if err:=a.Validate();err!=nil{t.Fatal(err)}
	if a.PixelSHA256!=b.PixelSHA256{t.Fatal("unstable pixel fingerprint")}
	candidates:=Compare(a,b,"image/png","image/jpeg")
	if len(candidates)!=2||candidates[0].Relation!="PIXEL_EQUIVALENT"||candidates[1].Relation!="FORMAT_VARIANT_OF"{t.Fatalf("relations: %+v",candidates)}
}
