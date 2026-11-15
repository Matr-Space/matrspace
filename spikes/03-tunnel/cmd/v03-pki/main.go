// v03-pki 生成验证用的证书（见 pki 包）。
package main

import (
	"flag"
	"log"

	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

func main() {
	dir := flag.String("out", "pki", "output directory")
	n := flag.Int("clusters", 500, "number of simulated clusters")
	flag.Parse()
	if err := pki.Generate(*dir, *n); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote PKI for %d clusters to %s", *n, *dir)
}
