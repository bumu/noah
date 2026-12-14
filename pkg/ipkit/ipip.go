package ipkit

import (
	"container/list"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"net"
	"noah/pkg/configkit"
	"os"
	"reflect"
	"strings"
	"sync"

	"github.com/ipipdotnet/ipdb-go"
)

const defaultIPDBCacheEntries = 4096

// FileIPDB reads an .ipdb database on demand via os.File.ReadAt (pread) so that
// large dual-stack databases (e.g. 300MB) can be queried inside low-memory
// containers (e.g. 200MB) without loading the file into the Go heap.
type FileIPDB struct {
	file      *os.File
	fileSize  int64
	dataStart int64
	nodeCount int
	v4offset  int
	meta      ipdb.MetaData
	refType   map[string]string

	cacheMu    sync.Mutex
	cacheMax   int
	cacheMap   map[string]*list.Element
	cacheOrder *list.List
}

type ipdbCacheEntry struct {
	key  string
	info *ipdb.CityInfo
}

var (
	cityInfoFieldMapOnce sync.Once
	cityInfoFieldMap     map[string]string
	asnInfoListType      = reflect.TypeOf([]ipdb.ASNInfo(nil))
	districtInfoType     = reflect.TypeOf(ipdb.DistrictInfo{})
)

func getCityInfoFieldMap() map[string]string {
	cityInfoFieldMapOnce.Do(func() {
		t := reflect.TypeOf(ipdb.CityInfo{})
		m := make(map[string]string, t.NumField())
		for i := 0; i < t.NumField(); i++ {
			tag := t.Field(i).Tag.Get("json")
			if idx := strings.IndexByte(tag, ','); idx >= 0 {
				tag = tag[:idx]
			}
			if tag != "" {
				m[tag] = t.Field(i).Name
			}
		}
		cityInfoFieldMap = m
	})
	return cityInfoFieldMap
}

// OpenFileIPDB opens an .ipdb file for low-memory on-demand queries.
// Only the metadata header and a bounded LRU result cache are kept in memory.
func OpenFileIPDB(path string, cacheSize int) (*FileIPDB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	closeOnErr := true
	defer func() {
		if closeOnErr {
			_ = f.Close()
		}
	}()

	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fileSize := stat.Size()
	if fileSize < 4 {
		return nil, ipdb.ErrFileSize
	}

	var lenBuf [4]byte
	if _, err := f.ReadAt(lenBuf[:], 0); err != nil {
		return nil, ipdb.ErrReadFull
	}
	metaLen := int64(binary.BigEndian.Uint32(lenBuf[:]))
	if metaLen <= 0 || fileSize < 4+metaLen {
		return nil, ipdb.ErrFileSize
	}

	metaBytes := make([]byte, metaLen)
	if _, err := f.ReadAt(metaBytes, 4); err != nil {
		return nil, ipdb.ErrReadFull
	}

	var meta ipdb.MetaData
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, err
	}
	if len(meta.Languages) == 0 || len(meta.Fields) == 0 || meta.NodeCount <= 0 {
		return nil, ipdb.ErrMetaData
	}

	dataStart := 4 + metaLen
	if fileSize != dataStart+int64(meta.TotalSize) {
		return nil, ipdb.ErrFileSize
	}

	db := &FileIPDB{
		file:      f,
		fileSize:  fileSize,
		dataStart: dataStart,
		nodeCount: meta.NodeCount,
		meta:      meta,
		refType:   getCityInfoFieldMap(),
		cacheMax:  cacheSize,
	}
	if cacheSize > 0 {
		db.cacheMap = make(map[string]*list.Element, min(cacheSize, 256))
		db.cacheOrder = list.New()
	}

	node := 0
	for i := 0; i < 96 && node < db.nodeCount; i++ {
		idx := 0
		if i >= 80 {
			idx = 1
		}
		node, err = db.readNode(node, idx)
		if err != nil {
			return nil, err
		}
	}
	db.v4offset = node

	closeOnErr = false
	return db, nil
}

// Close releases the underlying file descriptor.
func (db *FileIPDB) Close() error {
	if db == nil || db.file == nil {
		return nil
	}
	return db.file.Close()
}

func (db *FileIPDB) IsIPv4() bool {
	return (int(db.meta.IPVersion) & ipdb.IPv4) == ipdb.IPv4
}

func (db *FileIPDB) IsIPv6() bool {
	return (int(db.meta.IPVersion) & ipdb.IPv6) == ipdb.IPv6
}

func (db *FileIPDB) readNode(node, index int) (int, error) {
	off := db.dataStart + int64(node)*8 + int64(index)*4
	if off < db.dataStart || off+4 > db.fileSize {
		return 0, ipdb.ErrDatabaseError
	}
	var buf [4]byte
	if _, err := db.file.ReadAt(buf[:], off); err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint32(buf[:])), nil
}

func (db *FileIPDB) search(ip net.IP, bitCount int) (int, error) {
	node := 0
	if bitCount == 32 {
		node = db.v4offset
	}
	for i := 0; i < bitCount; i++ {
		if node >= db.nodeCount {
			break
		}
		bit := ((0xFF & int(ip[i>>3])) >> uint(7-(i%8))) & 1
		var err error
		node, err = db.readNode(node, bit)
		if err != nil {
			return -1, err
		}
	}
	if node > db.nodeCount {
		return node, nil
	}
	return -1, ipdb.ErrDataNotExists
}

func (db *FileIPDB) resolve(node int) ([]byte, error) {
	resolved := db.dataStart + int64(node-db.nodeCount) + int64(db.nodeCount)*8
	if resolved < db.dataStart || resolved+2 > db.fileSize {
		return nil, ipdb.ErrDatabaseError
	}

	var sizeBuf [2]byte
	if _, err := db.file.ReadAt(sizeBuf[:], resolved); err != nil {
		return nil, err
	}
	size := int64(binary.BigEndian.Uint16(sizeBuf[:]))
	if resolved+2+size > db.fileSize {
		return nil, ipdb.ErrDatabaseError
	}

	body := make([]byte, size)
	if size > 0 {
		if _, err := db.file.ReadAt(body, resolved+2); err != nil {
			return nil, err
		}
	}
	return body, nil
}

func (db *FileIPDB) resolveLanguage(preferred string) (int, error) {
	if off, ok := db.meta.Languages[preferred]; ok {
		return off, nil
	}
	for _, fallback := range []string{"CN", "EN"} {
		if off, ok := db.meta.Languages[fallback]; ok {
			return off, nil
		}
	}
	for _, off := range db.meta.Languages {
		return off, nil
	}
	return 0, ipdb.ErrNoSupportLanguage
}

// Find returns the raw field slice for addr in the requested language.
func (db *FileIPDB) Find(addr, language string) ([]string, error) {
	off, err := db.resolveLanguage(language)
	if err != nil {
		return nil, err
	}

	ipv := net.ParseIP(strings.TrimSpace(addr))
	if ipv == nil {
		return nil, ipdb.ErrIPFormat
	}

	var node int
	if ip4 := ipv.To4(); ip4 != nil {
		if !db.IsIPv4() {
			return nil, ipdb.ErrNoSupportIPv4
		}
		node, err = db.search(ip4, 32)
	} else if ip16 := ipv.To16(); ip16 != nil {
		if !db.IsIPv6() {
			return nil, ipdb.ErrNoSupportIPv6
		}
		node, err = db.search(ip16, 128)
	} else {
		return nil, ipdb.ErrIPFormat
	}
	if err != nil {
		return nil, err
	}

	body, err := db.resolve(node)
	if err != nil {
		return nil, err
	}

	parts := strings.Split(string(body), "\t")
	if off+len(db.meta.Fields) > len(parts) {
		return nil, ipdb.ErrDatabaseError
	}
	return parts[off : off+len(db.meta.Fields)], nil
}

// FindInfo resolves addr into a CityInfo struct, consulting the bounded LRU cache.
func (db *FileIPDB) FindInfo(addr, language string) (*ipdb.CityInfo, error) {
	ipv := net.ParseIP(strings.TrimSpace(addr))
	if ipv == nil {
		return nil, ipdb.ErrIPFormat
	}
	canonical := ipv.String()
	cacheKey := language + "|" + canonical

	if cached := db.getCache(cacheKey); cached != nil {
		copyInfo := *cached
		return &copyInfo, nil
	}

	fields, err := db.Find(canonical, language)
	if err != nil {
		return nil, err
	}

	info := &ipdb.CityInfo{}
	sv := reflect.ValueOf(info).Elem()
	for i, fieldName := range db.meta.Fields {
		structField, ok := db.refType[fieldName]
		if !ok {
			continue
		}
		sfv := sv.FieldByName(structField)
		if !sfv.IsValid() || !sfv.CanSet() {
			continue
		}
		v := fields[i]
		switch sfv.Type() {
		case reflect.TypeOf(""):
			sfv.SetString(v)
		case asnInfoListType:
			var asnInfoList []ipdb.ASNInfo
			if v != "" && json.Unmarshal([]byte(v), &asnInfoList) == nil {
				sfv.Set(reflect.ValueOf(asnInfoList))
			}
		case districtInfoType:
			var districtInfo ipdb.DistrictInfo
			if v != "" && json.Unmarshal([]byte(v), &districtInfo) == nil {
				sfv.Set(reflect.ValueOf(districtInfo))
			}
		}
	}

	db.putCache(cacheKey, info)
	copyInfo := *info
	return &copyInfo, nil
}

func (db *FileIPDB) getCache(key string) *ipdb.CityInfo {
	if db.cacheMax <= 0 {
		return nil
	}
	db.cacheMu.Lock()
	defer db.cacheMu.Unlock()
	if elem, ok := db.cacheMap[key]; ok {
		db.cacheOrder.MoveToFront(elem)
		return elem.Value.(*ipdbCacheEntry).info
	}
	return nil
}

func (db *FileIPDB) putCache(key string, info *ipdb.CityInfo) {
	if db.cacheMax <= 0 {
		return
	}
	stored := *info
	db.cacheMu.Lock()
	defer db.cacheMu.Unlock()
	if elem, ok := db.cacheMap[key]; ok {
		elem.Value.(*ipdbCacheEntry).info = &stored
		db.cacheOrder.MoveToFront(elem)
		return
	}
	if db.cacheOrder.Len() >= db.cacheMax {
		if tail := db.cacheOrder.Back(); tail != nil {
			evicted := tail.Value.(*ipdbCacheEntry)
			delete(db.cacheMap, evicted.key)
			db.cacheOrder.Remove(tail)
		}
	}
	elem := db.cacheOrder.PushFront(&ipdbCacheEntry{key: key, info: &stored})
	db.cacheMap[key] = elem
}

var (
	defaultDBMu     sync.RWMutex
	defaultDB       *FileIPDB
	defaultDBPath   string
	defaultDBFailed bool
)

func ipdbFilePath() string {
	return configkit.GlobalConfig.Ipdb.EffectivePath()
}

func getDefaultIPDB() (*FileIPDB, error) {
	path := ipdbFilePath()
	if path == "" {
		return nil, os.ErrNotExist
	}

	defaultDBMu.RLock()
	if defaultDBPath == path && defaultDB != nil {
		db := defaultDB
		defaultDBMu.RUnlock()
		return db, nil
	}
	if defaultDBPath == path && defaultDBFailed {
		defaultDBMu.RUnlock()
		return nil, os.ErrNotExist
	}
	defaultDBMu.RUnlock()

	defaultDBMu.Lock()
	defer defaultDBMu.Unlock()

	if defaultDBPath == path && defaultDB != nil {
		return defaultDB, nil
	}
	if defaultDBPath == path && defaultDBFailed {
		return nil, os.ErrNotExist
	}

	if defaultDB != nil {
		_ = defaultDB.Close()
		defaultDB = nil
	}

	db, err := OpenFileIPDB(path, defaultIPDBCacheEntries)
	defaultDBPath = path
	if err != nil {
		defaultDBFailed = true
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("ipdb: failed to open %s: %v", path, err)
		}
		return nil, err
	}
	defaultDBFailed = false
	defaultDB = db
	return db, nil
}

// ResetDefaultIPDB closes the cached global IPDB handle (useful for reloads and tests).
func ResetDefaultIPDB() {
	defaultDBMu.Lock()
	defer defaultDBMu.Unlock()
	if defaultDB != nil {
		_ = defaultDB.Close()
		defaultDB = nil
	}
	defaultDBPath = ""
	defaultDBFailed = false
}

func CheckIpV4File() bool {
	p := ipdbFilePath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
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
	return err == nil
}

func IpdbInit() {
	db, err := getDefaultIPDB()
	if err != nil {
		log.Printf("ipdb init skipped: %v", err)
		return
	}
	log.Printf("ipdb opened (on-demand ReadAt): path=%s ipv4=%v ipv6=%v nodes=%d",
		ipdbFilePath(), db.IsIPv4(), db.IsIPv6(), db.nodeCount)
}

func IpdbFind(findIp string) (*ipdb.CityInfo, error) {
	db, err := getDefaultIPDB()
	if err != nil {
		return nil, err
	}
	return db.FindInfo(findIp, "CN")
}

// IpdbFindWithLanguage queries the configured IPDB database in the specified language.
func IpdbFindWithLanguage(findIp, language string) (*ipdb.CityInfo, error) {
	db, err := getDefaultIPDB()
	if err != nil {
		return nil, err
	}
	if language == "" {
		language = "CN"
	}
	return db.FindInfo(findIp, language)
}

func FormatCityInfo(info *ipdb.CityInfo) string {
	if info == nil {
		return ""
	}
	return fmt.Sprintf("%s %s %s %s", info.CountryName, info.RegionName, info.CityName, info.IspDomain)
}
