package ipkit

import (
	"fmt"
	"log"
	"noah/pkg/configkit"
	"os"

	"github.com/ipipdotnet/ipdb-go"
)

func ipdbFilePath() string {
	return configkit.GlobalConfig.Ipdb.EffectivePath()
}

func CheckIpV4File() bool {
	p := ipdbFilePath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return !os.IsNotExist(err)
}

func CheckIpV6File() bool {
	p := configkit.GlobalConfig.Ipdb.Path
	if p == "" {
		p = configkit.GlobalConfig.Ipdb.Ipv6
	}
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return !os.IsNotExist(err)
}

func IpdbInit() {
	if !CheckIpV4File() {
		log.Println("ipdb config not found")
		return
	}

	dbPath := ipdbFilePath()
	db, err := ipdb.NewCity(dbPath)
	if err != nil {
		log.Fatal(err)
	}

	db.Reload(dbPath)
	fmt.Println("ipv4: ", db.IsIPv4())
	fmt.Println(db.Find("1.1.1.1", "CN"))
}

func IpdbFind(findIp string) (ret *ipdb.CityInfo, err error) {
	if !CheckIpV4File() {
		log.Println("ipdb config not found")
		return
	}

	dbPath := ipdbFilePath()
	db, err := ipdb.NewCity(dbPath)
	if err != nil {
		log.Fatal(err)
	}

	db.Reload(dbPath)
	fmt.Println("ipv4: ", db.IsIPv4())

	ret, err = db.FindInfo(findIp, "CN")
	return
}
