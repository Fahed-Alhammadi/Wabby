// mkgeo writes a tiny made-up country database for the screenshots. Local test traffic has no
// country, so run.sh gives whole address ranges to countries with this file. It is not real data
// and is never part of the image.
package main

import (
	"net"
	"os"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

func main() {
	tree, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "Demo-Country", RecordSize: 24})
	if err != nil {
		panic(err)
	}
	m := map[string]string{
		"20.0.0.0/8": "US", "31.0.0.0/8": "NL", "41.0.0.0/8": "ZA", "46.0.0.0/8": "DE", "58.0.0.0/8": "CN", "61.0.0.0/8": "JP",
		"77.0.0.0/8": "RU", "81.0.0.0/8": "GB", "86.0.0.0/8": "AE", "90.0.0.0/8": "FR", "103.0.0.0/8": "IN", "121.0.0.0/8": "KR",
		"139.0.0.0/8": "SG", "151.0.0.0/8": "IT", "177.0.0.0/8": "BR", "188.0.0.0/8": "SA", "200.0.0.0/8": "AR", "203.0.0.0/8": "AU",
		"156.0.0.0/8": "EG", "24.0.0.0/8": "CA", "83.0.0.0/8": "ES", "185.0.0.0/8": "SE", "176.0.0.0/8": "TR", "94.0.0.0/8": "PL",
	}
	for cidr, cc := range m {
		_, n, _ := net.ParseCIDR(cidr)
		if err := tree.Insert(n, mmdbtype.Map{"country": mmdbtype.Map{"iso_code": mmdbtype.String(cc)}}); err != nil {
			panic(err)
		}
	}
	f, err := os.Create(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if _, err := tree.WriteTo(f); err != nil {
		panic(err)
	}
}
