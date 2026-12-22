package scan

import (
	"github.com/medunes/gym/internal/ledger"
	"github.com/medunes/gym/internal/prompts"
)

type Estimate struct {
	Calls, Passes       int
	InTokens, OutTokens int
	PerGymTokens        int
}

func EstimateFor(chunks []ledger.Chunk, passes int) Estimate {
	const perToken = 4
	chapter := len(prompts.Chapter(""))
	merge := len(prompts.Merge("", "", ""))
	in, out := 0, 0
	for _, c := range chunks {
		in += chapter + c.Bytes
		out += 2400
	}
	episodes := len(chunks) * 3
	in += passes * (merge + episodes*380)
	out += passes * (1200 + episodes*80 + 800)
	return Estimate{
		Calls:        len(chunks) + passes,
		Passes:       passes,
		InTokens:     in / perToken,
		OutTokens:    out / perToken,
		PerGymTokens: (6000 + 8000 + prompts.PolishBytes() + 8000 + 8000) / perToken,
	}
}
