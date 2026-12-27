package factory

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	mathrand "math/rand"
	randv2 "math/rand/v2"
	"strings"
	"time"
)

// Data pools for realistic-looking fake data.
var (
	firstNames = []string{
		"Alice", "Bob", "Charlie", "Diana", "Edward",
		"Fiona", "George", "Hannah", "Ivan", "Julia",
		"Kevin", "Laura", "Michael", "Nina", "Oscar",
	}

	lastNames = []string{
		"Smith", "Johnson", "Williams", "Brown", "Jones",
		"Garcia", "Miller", "Davis", "Rodriguez", "Martinez",
		"Anderson", "Taylor", "Thomas", "Moore", "Jackson",
	}

	cities = []string{
		"New York", "London", "Tokyo", "Paris", "Berlin",
		"Sydney", "Toronto", "Mumbai", "São Paulo", "Cairo",
		"Seoul", "Rome", "Bangkok", "Istanbul", "Lagos",
	}

	countries = []string{
		"United States", "United Kingdom", "Japan", "France", "Germany",
		"Australia", "Canada", "India", "Brazil", "Egypt",
		"South Korea", "Italy", "Thailand", "Turkey", "Nigeria",
	}

	streetNames = []string{
		"Main St", "Oak Ave", "Elm St", "Park Blvd", "Cedar Ln",
		"Maple Dr", "Pine Rd", "Washington Ave", "Lake St", "Hill Rd",
	}

	emailDomains = []string{
		"example.com", "test.org", "mail.net", "demo.io", "sample.dev",
	}

	words = []string{
		"the", "quick", "brown", "fox", "jumps", "over", "lazy", "dog",
		"lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipiscing",
		"elit", "sed", "do", "eiusmod", "tempor",
	}
)

// DefaultFaker implements the Faker interface using a seeded random source.
type DefaultFaker struct {
	rng *mathrand.Rand
}

// NewFaker creates a new DefaultFaker with the given seed for reproducibility:
// the same seed gives the same values, UUIDs and dates included. Do not use a
// fixed seed for rows that are added to a table more than once, as the
// generated keys would repeat.
func NewFaker(seed int64) *DefaultFaker {
	return &DefaultFaker{
		rng: mathrand.New(mathrand.NewSource(seed)),
	}
}

// NewFakerWithRand creates a new DefaultFaker using the provided *math/rand.Rand.
func NewFakerWithRand(rng *mathrand.Rand) *DefaultFaker {
	return &DefaultFaker{rng: rng}
}

// newRandomFaker creates a DefaultFaker that is different every time. It does
// not go through NewFaker, because math/rand reduces a seed to 31 bits: too few
// to keep the UUIDs of many factories apart.
func newRandomFaker() *DefaultFaker {
	var seed [16]byte
	if _, err := cryptorand.Read(seed[:]); err != nil {
		return NewFaker(time.Now().UnixNano())
	}
	return NewFakerWithRand(mathrand.New(&pcgSource{randv2.NewPCG(
		binary.LittleEndian.Uint64(seed[:8]),
		binary.LittleEndian.Uint64(seed[8:]),
	)}))
}

// pcgSource makes a PCG generator, which has a 128-bit seed, usable as a
// math/rand source.
type pcgSource struct{ *randv2.PCG }

func (s *pcgSource) Int63() int64    { return int64(s.Uint64() >> 1) }
func (s *pcgSource) Seed(seed int64) { s.PCG.Seed(uint64(seed), 0) }

func (f *DefaultFaker) pick(pool []string) string {
	return pool[f.rng.Intn(len(pool))]
}

func (f *DefaultFaker) Name() string {
	return f.FirstName() + " " + f.LastName()
}

func (f *DefaultFaker) FirstName() string {
	return f.pick(firstNames)
}

func (f *DefaultFaker) LastName() string {
	return f.pick(lastNames)
}

// Email includes a random number, because the names and domains alone give so
// few addresses that a unique column would reject one within some dozens of rows.
func (f *DefaultFaker) Email() string {
	first := strings.ToLower(f.FirstName())
	last := strings.ToLower(f.LastName())
	domain := f.pick(emailDomains)
	return fmt.Sprintf("%s.%s%06d@%s", first, last, f.rng.Intn(1_000_000), domain)
}

func (f *DefaultFaker) Phone() string {
	// Format: +1-XXX-XXX-XXXX
	var b strings.Builder
	b.WriteString("+1-")
	for i := 0; i < 3; i++ {
		b.WriteByte(byte('0' + f.rng.Intn(10)))
	}
	b.WriteByte('-')
	for i := 0; i < 3; i++ {
		b.WriteByte(byte('0' + f.rng.Intn(10)))
	}
	b.WriteByte('-')
	for i := 0; i < 4; i++ {
		b.WriteByte(byte('0' + f.rng.Intn(10)))
	}
	return b.String()
}

func (f *DefaultFaker) Address() string {
	num := f.rng.Intn(9999) + 1
	street := f.pick(streetNames)
	return fmt.Sprintf("%d %s", num, street)
}

func (f *DefaultFaker) City() string {
	return f.pick(cities)
}

func (f *DefaultFaker) Country() string {
	return f.pick(countries)
}

// UUID generates a v4 UUID. It comes from the faker's own random source, so it
// is reproducible with a fixed seed, and not suitable as a secret.
func (f *DefaultFaker) UUID() string {
	var uuid [16]byte
	binary.LittleEndian.PutUint64(uuid[:8], f.rng.Uint64())
	binary.LittleEndian.PutUint64(uuid[8:], f.rng.Uint64())
	// Set version 4
	uuid[6] = (uuid[6] & 0x0f) | 0x40
	// Set variant bits
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uuid[0:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:16])
}

func (f *DefaultFaker) Paragraph() string {
	count := f.rng.Intn(3) + 3 // 3-5 sentences
	sentences := make([]string, count)
	for i := range sentences {
		sentences[i] = f.Sentence()
	}
	return strings.Join(sentences, " ")
}

func (f *DefaultFaker) Sentence() string {
	count := f.rng.Intn(6) + 4 // 4-9 words
	w := make([]string, count)
	for i := range w {
		w[i] = f.Word()
	}
	// Capitalize first word
	w[0] = strings.ToUpper(w[0][:1]) + w[0][1:]
	return strings.Join(w, " ") + "."
}

func (f *DefaultFaker) Word() string {
	return f.pick(words)
}

func (f *DefaultFaker) IntBetween(min, max int) int {
	if min >= max {
		return min
	}
	// The number of values can exceed the largest int.
	n := uint64(max) - uint64(min) + 1
	if n > 0 && n <= math.MaxInt {
		return min + f.rng.Intn(int(n))
	}
	for {
		if v := f.rng.Uint64(); n == 0 || v < n {
			return int(uint64(min) + v)
		}
	}
}

func (f *DefaultFaker) Float64Between(min, max float64) float64 {
	if min >= max {
		return min
	}
	return min + f.rng.Float64()*(max-min)
}

func (f *DefaultFaker) Bool() bool {
	return f.rng.Intn(2) == 1
}

func (f *DefaultFaker) Date() time.Time {
	// Random date between 2000-01-01 and 2030-12-31
	start := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2030, 12, 31, 23, 59, 59, 0, time.UTC)
	return f.DateBetween(start, end)
}

func (f *DefaultFaker) DateBetween(start, end time.Time) time.Time {
	if !start.Before(end) {
		return start
	}
	delta := end.Unix() - start.Unix()
	if delta == 0 {
		return start // less than a second apart
	}
	// Not start.Add: a time.Duration holds no more than 292 years.
	sec := start.Unix() + f.rng.Int63n(delta)
	return time.Unix(sec, int64(start.Nanosecond())).In(start.Location())
}

func (f *DefaultFaker) Pick(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return items[f.rng.Intn(len(items))]
}
