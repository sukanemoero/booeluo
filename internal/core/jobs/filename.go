package jobs

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidOriginalFilename validates optional display metadata, never a path.
func ValidOriginalFilename(name string)bool{
	if len(name)>255||!utf8.ValidString(name)||name=="."||name==".."||strings.ContainsAny(name,"/\\"){return false}
	for _,r:=range name{if unicode.IsControl(r){return false}}
	return true
}
