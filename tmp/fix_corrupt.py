src = open('internal/memory/memory.go').read()
start = src.index('\n[Earlier new_content')
end_marker = '\t// RAG chunks: knowledge documents + cross-chat conversation recall.\n'
end = src.index(end_marker) + len(end_marker)
new_block = """\t// RAG chunks: knowledge documents + cross-chat conversation recall.
\t// Episode chunks from OTHER sessions surface as cross-chat memory with
\t// provenance; same-session episode chunks are already in RecentTurns.
\tvar hits []store.Hit
\tif db != nil && in.Query != "" {
\t\thits, _ = db.SearchHybrid(in.Query, 8, 60)
\t}
\tvar ragLines []string
\tvar crossLines []string
\tragTok, crossTok := 0, 0
\thasDense, hasLex := false, false
\tfor _, h := range hits {
\t\tif h.VectorRank > 0 {
\t\t\thasDense = true
\t\t}
\t\tif h.BM25Rank > 0 {
\t\t\thasLex = true
\t\t}
\t\ttok := EstTokens(h.Text) + 8
\t\tif h.EpisodeID > 0 {
\t\t\tsess, when, ok := db.EpisodeProvenance(h.EpisodeID)
\t\t\tif in.SessionID > 0 && ok && sess == in.SessionID {
\t\t\t\tcontinue
\t\t\t}
\t\t\tif in.ExcludeEpisodeIDs != nil && in.ExcludeEpisodeIDs[h.EpisodeID] {
\t\t\t\ttrace.DroppedTurns = append(trace.DroppedTurns, h.EpisodeID)
\t\t\t\tcontinue
\t\t\t}
\t\t\tline := fmt.Sprintf("- (session #%d, %s) %s", sess, when, truncateRunes(h.Text, 600))
\t\t\tif crossTok+tok > alloc["rag"] && len(crossLines) > 0 {
\t\t\t\tcontinue
\t\t\t}
\t\t\tcrossLines = append(crossLines, line)
\t\t\tcrossTok += tok
\t\t\ttrace.CrossChatHits = append(trace.CrossChatHits, RAGHitTrace{
\t\t\t\tChunkID: h.ChunkID, Score: h.RRFScore, BM25Rank: h.BM25Rank, DenseRank: h.VectorRank,
\t\t\t\tPreview: truncateRunes(h.Text, 120),
\t\t\t})
\t\t\tcontinue
\t\t}
\t\tline := fmt.Sprintf("- [%s] %s", h.Source, truncateRunes(h.Text, 600))
\t\tif ragTok+tok > alloc["rag"] && len(ragLines) > 0 {
\t\t\tbreak
\t\t}
\t\tragLines = append(ragLines, line)
\t\tragTok += tok
\t\ttrace.RAGHits = append(trace.RAGHits, RAGHitTrace{
\t\t\tChunkID: h.ChunkID, Score: h.RRFScore, BM25Rank: h.BM25Rank, DenseRank: h.VectorRank,
\t\t\tPreview: truncateRunes(h.Text, 120),
\t\t})
\t}
\tif len(ragLines) > 0 {
\t\tsections = append(sections, TraceSection{Name: "rag", Tokens: ragTok, Items: len(ragLines)})
\t\tused += ragTok
\t}
\tif len(crossLines) > 0 {
\t\tsections = append(sections, TraceSection{Name: "cross_chat", Tokens: crossTok, Items: len(crossLines)})
\t\tused += crossTok
\t\tswitch {
\t\tcase hasDense && hasLex:
\t\t\ttrace.RecallMode = "hybrid"
\t\tcase hasDense:
\t\t\ttrace.RecallMode = "dense"
\t\tdefault:
\t\t\ttrace.RecallMode = "lexical"
\t\t}
\t}
"""
open('internal/memory/memory.go','w').write(src[:start] + '\n' + new_block + src[end:])
print("patched")
