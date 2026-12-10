package listenbrainz

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"music/internal/library"
)

type mockStorage struct {
	mu        sync.Mutex
	scrobbles map[string]*library.ScrobbleEntry
}

func newMockStorage() *mockStorage {
	return &mockStorage{
		scrobbles: make(map[string]*library.ScrobbleEntry),
	}
}

func (m *mockStorage) EnqueueScrobble(entry *library.ScrobbleEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = fmt.Sprintf("scrobble-%s-%d", entry.TrackID, entry.ListenedAt)
	}
	entryCopy := *entry
	m.scrobbles[entry.ID] = &entryCopy
	return nil
}

func (m *mockStorage) GetPendingScrobbles(limit int) ([]library.ScrobbleEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res []library.ScrobbleEntry
	for _, s := range m.scrobbles {
		if (s.Status == library.ScrobbleStatusPending || s.Status == library.ScrobbleStatusFailed) && s.RetryCount < 10 {
			res = append(res, *s)
			if len(res) >= limit {
				break
			}
		}
	}
	return res, nil
}

func (m *mockStorage) GetPendingScrobblesCount() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, s := range m.scrobbles {
		if (s.Status == library.ScrobbleStatusPending || s.Status == library.ScrobbleStatusFailed) && s.RetryCount < 10 {
			count++
		}
	}
	return count, nil
}

func (m *mockStorage) UpdateScrobbleStatus(id string, status library.ScrobbleStatus, lastErr string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.scrobbles[id]; ok {
		s.Status = status
		s.LastError = lastErr
		if status == library.ScrobbleStatusFailed {
			s.RetryCount++
		}
	}
	return nil
}

func (m *mockStorage) ResetFailedScrobbles() (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var count int64
	for _, s := range m.scrobbles {
		if s.Status == library.ScrobbleStatusFailed {
			s.Status = library.ScrobbleStatusPending
			s.RetryCount = 0
			s.LastError = ""
			count++
		}
	}
	return count, nil
}

// 1. Autenticação e payloads
func TestAuthenticationAndPayloads(t *testing.T) {
	var playingNowReceived map[string]interface{}
	var singleReceived map[string]interface{}
	var authHeader string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		if authHeader != "Token test-user-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/1/validate-token":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code": 200, "message": "Token valid.", "user_name": "listener_dev", "valid": true}`))
		case "/1/submit-listens":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			listenType, _ := body["listen_type"].(string)
			if listenType == "playing_now" {
				playingNowReceived = body
			} else if listenType == "single" {
				singleReceived = body
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "ok"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-user-token")

	// Validate token
	userName, valid, err := client.ValidateToken(context.Background())
	if err != nil || !valid || userName != "listener_dev" {
		t.Fatalf("ValidateToken failed: user=%s, valid=%v, err=%v", userName, valid, err)
	}
	if authHeader != "Token test-user-token" {
		t.Errorf("expected Authorization 'Token test-user-token', got %q", authHeader)
	}

	// Test SendPlayingNow payload
	track := &library.Track{
		ID:                  "track-1",
		Title:               "Sacrificium",
		ArtistName:          "Xandria",
		AlbumTitle:          "Sacrificium",
		Duration:            435,
		TrackNumber:         1,
		MusicBrainzTrackID:  "mb-rec-123",
		MusicBrainzArtistID: "mb-art-456",
		MusicBrainzAlbumID:  "mb-rel-789",
	}

	err = client.SendPlayingNow(context.Background(), track)
	if err != nil {
		t.Fatalf("SendPlayingNow failed: %v", err)
	}

	if playingNowReceived == nil {
		t.Fatalf("playing_now was not received by test server")
	}
	payloadList, _ := playingNowReceived["payload"].([]interface{})
	if len(payloadList) == 0 {
		t.Fatalf("empty payload list in playing_now")
	}
	firstItem := payloadList[0].(map[string]interface{})
	meta := firstItem["track_metadata"].(map[string]interface{})
	if meta["track_name"] != "Sacrificium" || meta["artist_name"] != "Xandria" || meta["release_name"] != "Sacrificium" {
		t.Errorf("unexpected metadata in playing_now: %+v", meta)
	}
	addInfo := meta["additional_info"].(map[string]interface{})
	if addInfo["recording_mbid"] != "mb-rec-123" || addInfo["release_mbid"] != "mb-rel-789" {
		t.Errorf("unexpected MBIDs in playing_now additional_info: %+v", addInfo)
	}

	// Test SendListen (single) payload
	entry := &library.ScrobbleEntry{
		ID:                  "scrob-1",
		TrackTitle:          "Sacrificium",
		ArtistName:          "Xandria",
		AlbumTitle:          "Sacrificium",
		Duration:            435,
		MusicBrainzTrackID:  "mb-rec-123",
		MusicBrainzArtistID: "mb-art-456",
		MusicBrainzAlbumID:  "mb-rel-789",
		ListenedAt:          1700000000,
	}
	err = client.SendListen(context.Background(), entry)
	if err != nil {
		t.Fatalf("SendListen failed: %v", err)
	}
	if singleReceived == nil {
		t.Fatalf("single listen was not received by test server")
	}
	singleList, _ := singleReceived["payload"].([]interface{})
	singleItem := singleList[0].(map[string]interface{})
	listenedAt := int64(singleItem["listened_at"].(float64))
	if listenedAt != 1700000000 {
		t.Errorf("expected listened_at 1700000000, got %d", listenedAt)
	}
}

// 2. Reprodução elegível (música >= 30s e 50% ou cap de 240s)
func TestScrobbleEligibility_StandardAndCapped(t *testing.T) {
	client := NewClient("http://mock.local", "dummy-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	// Caso A: Faixa de 200s (limiar de 50% = 100s)
	trackA := &library.Track{ID: "t-200", Title: "Song 200s", ArtistName: "Artist A", Duration: 200}
	svc.OnTrackStarted(trackA)

	// Simula reprodução contínua com ticks de 0.5s até 99.5s
	for pos := 0.5; pos <= 99.5; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Errorf("track should not be scrobbled at 99.5s (threshold is 100s)")
	}

	// Passa de 100s
	svc.OnPositionUpdate(100.5, true)
	if !svc.IsScrobbled() {
		t.Errorf("track should be scrobbled at 100.5s")
	}
	if count, _ := st.GetPendingScrobblesCount(); count != 1 {
		t.Errorf("expected 1 scrobble in storage, got %d", count)
	}

	// Caso B: Faixa longa de 600s (limiar de 50% seria 300s, mas limitado a 240s)
	trackB := &library.Track{ID: "t-600", Title: "Long Symphony", ArtistName: "Artist B", Duration: 600}
	svc.OnTrackStarted(trackB)

	// Reproduz até 239.5s
	for pos := 0.5; pos <= 239.5; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Errorf("long track should not be scrobbled before 240s cap")
	}

	// Atinge 240.5s
	svc.OnPositionUpdate(240.5, true)
	if !svc.IsScrobbled() {
		t.Errorf("long track should be scrobbled at 240s cap")
	}
	if count, _ := st.GetPendingScrobblesCount(); count != 2 {
		t.Errorf("expected 2 scrobbles in storage, got %d", count)
	}
}

// 3. Reprodução interrompida antes do limite (< 30s ou interrompida antes do threshold)
func TestScrobbleEligibility_InterruptedOrShort(t *testing.T) {
	client := NewClient("http://mock.local", "dummy-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	// Faixa normal de 200s interrompida aos 40s (troca de faixa)
	track1 := &library.Track{ID: "t-1", Title: "Track 1", Duration: 200}
	svc.OnTrackStarted(track1)
	for pos := 0.5; pos <= 40.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Errorf("track 1 was scrobbled prematurely at 40s")
	}

	// Troca para outra faixa
	track2 := &library.Track{ID: "t-2", Title: "Track 2", Duration: 180}
	svc.OnTrackStarted(track2)
	if svc.IsScrobbled() {
		t.Errorf("new track should start with scrobbled = false")
	}
	if count, _ := st.GetPendingScrobblesCount(); count != 0 {
		t.Errorf("interrupted track 1 must not produce a scrobble in queue")
	}

	// Faixa curta < 30s (ex: vinheta de 25s) tocada até o fim (100%)
	shortTrack := &library.Track{ID: "t-short", Title: "Intro", Duration: 25}
	svc.OnTrackStarted(shortTrack)
	for pos := 0.5; pos <= 25.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Errorf("tracks under 30s must never be scrobbled")
	}
	if count, _ := st.GetPendingScrobblesCount(); count != 0 {
		t.Errorf("short track must not produce a scrobble in queue")
	}
}

// 4. Pause e Resume (tempo em pausa não conta)
func TestScrobbleEligibility_PauseAndResume(t *testing.T) {
	client := NewClient("http://mock.local", "dummy-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	track := &library.Track{ID: "t-pause", Title: "Pause Test", Duration: 200} // threshold = 100s
	svc.OnTrackStarted(track)

	// Toca 40s
	for pos := 0.5; pos <= 40.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.EffectiveListeningTime() < 39.0 || svc.EffectiveListeningTime() > 41.0 {
		t.Fatalf("expected ~40s effective listening, got %f", svc.EffectiveListeningTime())
	}

	// Pausa por 100 ticks (simulando 50 segundos em pausa)
	for i := 0; i < 100; i++ {
		svc.OnPositionUpdate(40.0, false)
	}
	// Tempo efetivo não pode ter mudado
	if svc.EffectiveListeningTime() > 41.0 {
		t.Fatalf("pause should not advance effective listening time, got %f", svc.EffectiveListeningTime())
	}

	// Retoma reprodução a partir de 40s até 99s
	for pos := 40.5; pos <= 99.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Errorf("track should not be scrobbled at 99s")
	}

	// Toca até 100.5s efetivos
	svc.OnPositionUpdate(100.0, true)
	svc.OnPositionUpdate(100.5, true)

	if !svc.IsScrobbled() {
		t.Errorf("track should be scrobbled after reaching 100s effective listening time")
	}
}

// 5. Seek (não contabilizado como reprodução efetiva)
func TestScrobbleEligibility_Seek(t *testing.T) {
	client := NewClient("http://mock.local", "dummy-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	track := &library.Track{ID: "t-seek", Title: "Seek Test", Duration: 200} // threshold = 100s
	svc.OnTrackStarted(track)

	// Ouve 10 segundos
	for pos := 0.5; pos <= 10.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.EffectiveListeningTime() > 10.5 {
		t.Fatalf("effective listening after 10s should be ~10s, got %f", svc.EffectiveListeningTime())
	}

	// Salta abruptamente de 10s para 150s (seek para frente de 140s)
	svc.OnPositionUpdate(150.0, true)
	if svc.EffectiveListeningTime() > 10.5 {
		t.Errorf("seek jump must not be counted in effective listening time, got %f", svc.EffectiveListeningTime())
	}
	if svc.IsScrobbled() {
		t.Errorf("jumping past threshold via seek must not trigger scrobble")
	}

	// Salta para trás de 150s para 20s (seek para trás)
	svc.OnPositionUpdate(20.0, true)
	if svc.EffectiveListeningTime() > 10.5 {
		t.Errorf("backward seek must not add effective time, got %f", svc.EffectiveListeningTime())
	}

	// Ouve normalmente de 20s por mais 90.5 segundos (alcançando 10 + 90.5 = 100.5s de escuta real)
	for pos := 20.5; pos <= 111.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}

	if !svc.IsScrobbled() {
		t.Errorf("track should be scrobbled after accumulating 100s of actual listening")
	}
}

// 6. Repetição da mesma faixa (deve gerar novo scrobble com novo timestamp)
func TestScrobbleRepeatSameTrack(t *testing.T) {
	client := NewClient("http://mock.local", "dummy-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	track := &library.Track{ID: "t-repeat", Title: "Repeat Song", Duration: 100} // threshold = 50s

	// Primeira reprodução
	svc.OnTrackStarted(track)
	svc.trackStart = time.Unix(1700000000, 0)
	for pos := 0.5; pos <= 51.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if !svc.IsScrobbled() {
		t.Fatalf("first play should be scrobbled")
	}

	// Segunda reprodução da mesma música (ex: loop) com novo timestamp de início
	svc.OnTrackStarted(track)
	svc.trackStart = time.Unix(1700000100, 0)
	if svc.IsScrobbled() {
		t.Fatalf("repeat play must reset scrobbled state")
	}

	for pos := 0.5; pos <= 51.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if !svc.IsScrobbled() {
		t.Fatalf("second play should also be scrobbled")
	}

	count, _ := st.GetPendingScrobblesCount()
	if count != 2 {
		t.Errorf("expected 2 distinct scrobbles in queue for repeated plays, got %d", count)
	}
}

// 7. Falhas HTTP e timeout
func TestHTTPFailuresAndTimeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simula erro 500 do servidor ListenBrainz
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error": "Internal server error for test-token"}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-token")
	st := newMockStorage()
	svc := NewService(client, st, true)
	defer svc.Close()

	track := &library.Track{ID: "t-fail", Title: "Fail Track", Duration: 60}
	svc.OnTrackStarted(track)
	for pos := 0.5; pos <= 31.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}

	// OnPositionUpdate schedules the sync. Wait for it to persist the failure
	// before reading the queue.
	svc.wg.Wait()

	pending, err := st.GetPendingScrobbles(10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 scrobble in storage, got %d", len(pending))
	}
	if pending[0].Status != library.ScrobbleStatusFailed {
		t.Errorf("expected status 'failed', got %s", pending[0].Status)
	}
	if pending[0].RetryCount != 1 {
		t.Errorf("expected retry_count 1, got %d", pending[0].RetryCount)
	}
	if !strings.Contains(pending[0].LastError, "500") {
		t.Errorf("expected last_error to contain 500, got %s", pending[0].LastError)
	}
	if strings.Contains(pending[0].LastError, "test-token") {
		t.Fatal("remote response caused token to leak into persisted error")
	}
}

// 8. Persistência e retry da fila
func TestQueuePersistenceAndRetry(t *testing.T) {
	var serverHealthy bool
	var scrobblesReceived int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !serverHealthy {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		scrobblesReceived++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status": "ok"}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	// Insere scrobble que já falhou previamente
	failedEntry := &library.ScrobbleEntry{
		ID:         "failed-entry-1",
		TrackTitle: "Retry Track",
		ArtistName: "Artist",
		Status:     library.ScrobbleStatusFailed,
		RetryCount: 1,
		ListenedAt: 1700000000,
	}
	_ = st.EnqueueScrobble(failedEntry)

	// 1ª tentativa: servidor offline
	serverHealthy = false
	svc.Sync()
	if scrobblesReceived != 0 {
		t.Fatalf("no scrobble should succeed while server is unhealthy")
	}

	// 2ª tentativa: servidor recuperado
	serverHealthy = true
	svc.Sync()
	if scrobblesReceived != 1 {
		t.Fatalf("expected 1 scrobble received on retry, got %d", scrobblesReceived)
	}

	// Verifica se foi atualizado para 'sent' no storage
	if count, _ := st.GetPendingScrobblesCount(); count != 0 {
		t.Errorf("expected 0 pending scrobbles after successful retry, got %d", count)
	}
}

// 9. Ausência de token
func TestNoTokenConfigured(t *testing.T) {
	client := NewClient("https://api.listenbrainz.org", "")
	if client.IsConfigured() {
		t.Errorf("expected IsConfigured to be false with empty token")
	}

	// ValidateToken deve retornar erro sem tentar conexão
	_, valid, err := client.ValidateToken(context.Background())
	if err == nil || valid {
		t.Errorf("expected error from ValidateToken with no token")
	}

	// SendPlayingNow e SendListen devem ser no-op seguros
	err = client.SendPlayingNow(context.Background(), &library.Track{Title: "Test"})
	if err != nil {
		t.Errorf("SendPlayingNow should return nil without token, got %v", err)
	}
	err = client.SendListen(context.Background(), &library.ScrobbleEntry{TrackTitle: "Test"})
	if err != nil {
		t.Errorf("SendListen should return nil without token, got %v", err)
	}

	// Status deve indicar token não configurado e não vazar nenhum dado
	st := newMockStorage()
	svc := NewService(client, st, true)
	status := svc.Status()
	if !strings.Contains(status, "não configurado") {
		t.Errorf("expected status to mention 'não configurado', got: %s", status)
	}
}

// 10. Observabilidade: Status e Sync
func TestObservabilityStatusAndSync(t *testing.T) {
	// A: Desativado
	svcDisabled := NewService(NewClient("", ""), newMockStorage(), false)
	if !strings.Contains(svcDisabled.Status(), "Desativado") {
		t.Errorf("expected disabled message, got: %s", svcDisabled.Status())
	}

	// B: Ativado com token
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status": "ok"}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "secret-user-token")
	st := newMockStorage()
	_ = st.EnqueueScrobble(&library.ScrobbleEntry{ID: "p1", Status: library.ScrobbleStatusPending})

	svc := NewService(client, st, true)
	svc.username = "test_listener"
	svc.isValid = true

	statusBefore := svc.Status()
	if strings.Contains(statusBefore, "secret-user-token") {
		t.Fatalf("CRITICAL: token was leaked in status string!")
	}
	if !strings.Contains(statusBefore, "Pendentes: 1") {
		t.Errorf("expected 'Pendentes: 1', got: %s", statusBefore)
	}
	if !strings.Contains(statusBefore, "Último sync: nunca") {
		t.Errorf("expected 'Último sync: nunca', got: %s", statusBefore)
	}

	// Sincroniza
	svc.Sync()
	statusAfter := svc.Status()
	if !strings.Contains(statusAfter, "Pendentes: 0") {
		t.Errorf("expected 'Pendentes: 0' after sync, got: %s", statusAfter)
	}
	if strings.Contains(statusAfter, "Último sync: nunca") {
		t.Errorf("expected last sync time to be updated, got: %s", statusAfter)
	}
}

// 11. Teste de drenagem em lote (> 25 faixas na fila)
func TestSync_BatchDrainingMultipleBatches(t *testing.T) {
	syncedCount := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		syncedCount++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status": "ok"}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "secret-user-token")
	st := newMockStorage()

	// Enfileira 35 itens (mais que o batchSize de 25)
	for i := 1; i <= 35; i++ {
		_ = st.EnqueueScrobble(&library.ScrobbleEntry{
			ID:         fmt.Sprintf("scrobble-%03d", i),
			TrackTitle: fmt.Sprintf("Title %d", i),
			ArtistName: "Artist",
			Status:     library.ScrobbleStatusPending,
			ListenedAt: int64(1700000000 + i),
		})
	}

	countBefore, _ := st.GetPendingScrobblesCount()
	if countBefore != 35 {
		t.Fatalf("expected 35 pending before sync, got %d", countBefore)
	}

	svc := NewService(client, st, true)
	svc.Sync()

	if syncedCount != 35 {
		t.Errorf("expected 35 synced items via multi-batch drain, got %d", syncedCount)
	}

	countAfter, _ := st.GetPendingScrobblesCount()
	if countAfter != 0 {
		t.Errorf("expected 0 pending after sync, got %d", countAfter)
	}
}

// 12. Teste de atualização dinâmica de duração da faixa
func TestUpdateTrackDuration_Fallback(t *testing.T) {
	client := NewClient("http://localhost", "secret-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	zeroDurTrack := &library.Track{
		ID:         "track-zero-dur",
		Title:      "Zero Duration Song",
		ArtistName: "Unknown Artist",
		Duration:   0.0,
	}

	svc.OnTrackStarted(zeroDurTrack)
	// Com duração 0, avança até 20s mas não atinge elegibilidade
	for pos := 0.5; pos <= 20.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Fatalf("track with duration <= 0 must not be scrobbled")
	}

	// Player mpv detecta a duração real dinamicamente (100 segundos)
	svc.UpdateTrackDuration(100.0)

	// Agora threshold é 50s. Avança de 20s até 51s (além dos 50s)
	for pos := 20.5; pos <= 51.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}

	if !svc.IsScrobbled() {
		t.Fatalf("track should be scrobbled after dynamic duration update and threshold reached")
	}

	pending, _ := st.GetPendingScrobbles(5)
	if len(pending) != 1 {
		t.Fatalf("expected 1 scrobble enqueued, got %d", len(pending))
	}
	if pending[0].Duration != 100.0 {
		t.Errorf("expected enqueued scrobble duration 100.0, got %f", pending[0].Duration)
	}
}

// 13. Teste de fallback em OnTrackFinished
func TestOnTrackFinished_Fallback(t *testing.T) {
	client := NewClient("http://localhost", "secret-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	track := &library.Track{
		ID:         "finish-trk-1",
		Title:      "Finish Song",
		ArtistName: "Finisher",
		Duration:   120.0,
	}

	svc.OnTrackStarted(track)

	// Suponha que ticks sofreram delay e só acumularam 40s (menos que o threshold de 60s)
	for pos := 0.5; pos <= 40.0; pos += 0.5 {
		svc.OnPositionUpdate(pos, true)
	}
	if svc.IsScrobbled() {
		t.Fatalf("track should not be scrobbled yet at 40s")
	}

	// Música termina e dispara OnTrackFinished aos 120s
	svc.OnTrackFinished(track, 120.0, 120.0)

	if !svc.IsScrobbled() {
		t.Fatalf("track must be scrobbled by OnTrackFinished fallback")
	}

	pending, _ := st.GetPendingScrobbles(5)
	if len(pending) != 1 {
		t.Fatalf("expected 1 scrobble in storage, got %d", len(pending))
	}
	if pending[0].TrackTitle != "Finish Song" {
		t.Errorf("unexpected track in storage: %s", pending[0].TrackTitle)
	}

	// Chamar OnTrackFinished novamente não deve duplicar
	svc.OnTrackFinished(track, 120.0, 120.0)
	pendingAfter, _ := st.GetPendingScrobbles(5)
	if len(pendingAfter) != 1 {
		t.Fatalf("duplicate scrobble created on second OnTrackFinished call")
	}
}

// 14. Teste de RetryFailed
func TestRetryFailed(t *testing.T) {
	client := NewClient("http://localhost", "secret-token")
	st := newMockStorage()
	svc := NewService(client, st, true)

	_ = st.EnqueueScrobble(&library.ScrobbleEntry{
		ID:         "failed-1",
		TrackTitle: "Failed Song",
		Status:     library.ScrobbleStatusFailed,
		RetryCount: 10,
	})

	count, err := svc.RetryFailed()
	if err != nil {
		t.Fatalf("RetryFailed returned error: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 reset scrobble, got %d", count)
	}

	st.mu.Lock()
	entry := *st.scrobbles["failed-1"]
	st.mu.Unlock()

	if entry.Status != library.ScrobbleStatusPending || entry.RetryCount != 0 {
		t.Errorf("expected entry to be reset to pending and retry_count=0, got status=%s, retries=%d", entry.Status, entry.RetryCount)
	}
}

func TestClientRejectsTokenOverNonLoopbackHTTP(t *testing.T) {
	client := NewClient("http://example.com", "secret-token")
	_, _, err := client.ValidateToken(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected insecure endpoint rejection, got %v", err)
	}
	err = client.SendPlayingNow(context.Background(), &library.Track{Title: "Safe"})
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected insecure submission rejection, got %v", err)
	}
}
