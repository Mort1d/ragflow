//go:build integration

package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// TestZZCharsetDemo uploads files as Windows programs save them, parses them
// with the running server and searches for words the files contain.
func TestZZCharsetDemo(t *testing.T) {
	for _, f := range []struct {
		name, text, question string
		enc                  encoding.Encoding
	}{
		{"utf8-control.txt", "Гарантийный срок на оборудование составляет двенадцать месяцев со дня передачи товара покупателю. Поставщик обязан устранить недостатки в течение десяти рабочих дней.", "гарантийный срок", unicode.UTF8},
		{"contract-cp1251.txt", "Гарантийный срок на оборудование составляет двенадцать месяцев со дня передачи товара покупателю. Поставщик обязан устранить недостатки в течение десяти рабочих дней.", "гарантийный срок", charmap.Windows1251},
		{"prices-cp1251.csv", "Наименование;Количество;Цена;Поставщик\r\nБолт М8;100;12,50;ООО Метиз\r\nГайка М8;250;4,20;ООО Метиз\r\nШайба 8;500;1,10;ЗАО Крепёж\r\nСаморез;1000;0,95;ООО Крепёж-Сервис\r\n", "саморез", charmap.Windows1251},
		{"artikel-cp1252.csv", "Artikel;Größe;Händler\r\nSchlüssel;groß;Müller\r\nTürgriff;klein;Jäger\r\n", "Schlüssel", charmap.Windows1252},
		{"kunder-cp1252.csv", "Navn;By\r\nSøren;Ålborg\r\nJørgen;Århus\r\nBjørn;Køge\r\n", "Jørgen", charmap.Windows1252},
		{"contract-gbk.txt", "设备的保修期为自货物交付买方之日起十二个月。供应商应在收到书面通知后十个工作日内消除缺陷。", "保修期", simplifiedchinese.GBK},
	} {
		data, err := f.enc.NewEncoder().Bytes([]byte(f.text))
		if err != nil {
			t.Fatal(err)
		}
		dataset := createRESTDataset(t, apiObject{"parse_type": 1, "parser_id": "general"})
		id := dataset["id"].(string)
		doc := object(t, uploadRESTDocuments(t, TestConfig, id, []documentUpload{{Name: f.name, Content: data}})[0])
		docID := doc["id"].(string)
		restOK(t, restCall(t, TestConfig, http.MethodPost, documentRESTPath(id)+"/parse", apiObject{"document_ids": []string{docID}}, nil))
		done := waitRESTDocumentStatus(t, id, []string{docID}, "COMPLETED")[0]
		chunks := object(t, restOK(t, restCall(t, TestConfig, http.MethodGet, documentRESTPath(id)+"/"+docID+"/chunks", nil, nil))["data"])
		hits := 0
		for i := 0; i < 20 && hits == 0; i++ {
			_, found := retrievalChunks(t, restCall(t, TestConfig, http.MethodPost, "/retrieval", apiObject{"dataset_ids": []string{id}, "question": f.question, "vector_similarity_weight": 0, "include_knowledge_compilation": false}, nil))
			hits = len(found)
			sleepDemo()
		}
		text := ""
		for _, c := range array(t, chunks["chunks"]) {
			text += object(t, c)["content"].(string) + " "
		}
		r := []rune(text)
		fmt.Printf("DEMO %-20s status=%v search %q: %d hit(s); chunk: %q\n", f.name, done["ingestion_status"], f.question, hits, string(r[:min(len(r), 90)]))
	}
}

func sleepDemo() { time.Sleep(500 * time.Millisecond) }
