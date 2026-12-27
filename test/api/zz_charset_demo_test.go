//go:build integration

package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// TestZZCharsetDemo puts one file, saved the way a Windows program saves it,
// among twelve UTF-8 documents, parses them all with the running server and
// asks a question only that file answers, with default retrieval settings.
func TestZZCharsetDemo(t *testing.T) {
	others := []string{
		"Отпуск сотрудника составляет двадцать восемь календарных дней в году. Заявление подают за две недели.",
		"Офис открыт с девяти утра до шести вечера. В пятницу рабочий день короче на один час.",
		"Для входа в систему нужны логин и пароль. Пароль меняют раз в три месяца.",
		"Доставка по городу занимает два дня. Самовывоз со склада возможен в день заказа.",
		"Командировочные расходы возмещают по чекам. Отчёт сдают в бухгалтерию в течение трёх дней.",
		"Резервные копии базы делают каждую ночь. Хранят их тридцать дней.",
		"Парковка у здания платная. Сотрудникам выдают карту на въезд.",
		"Счёт действителен пять банковских дней. Оплата принимается только в рублях.",
		"Новый сотрудник проходит инструктаж по безопасности в первый день работы.",
		"Склад принимает грузы по будням. Тяжёлые грузы разгружают погрузчиком.",
		"Скидка десять процентов действует при заказе от ста единиц товара.",
		"Совещание отдела проходит по понедельникам в большой переговорной.",
	}
	contract := "Гарантийный срок на оборудование составляет двенадцать месяцев со дня передачи товара покупателю. Поставщик обязан устранить недостатки в течение десяти рабочих дней."
	prices := "Наименование;Количество;Цена;Поставщик\r\nБолт М8;100;12,50;ООО Метиз\r\nГайка М8;250;4,20;ООО Метиз\r\nШайба 8;500;1,10;ЗАО Крепёж\r\nСаморез;1000;0,95;ООО Крепёж-Сервис\r\n"
	for _, f := range []struct {
		name, text, question string
		enc                  encoding.Encoding
	}{
		{"contract-utf8.txt", contract, "Какой гарантийный срок на оборудование?", unicode.UTF8},
		{"contract-cp1251.txt", contract, "Какой гарантийный срок на оборудование?", charmap.Windows1251},
		{"contract-koi8r.txt", contract, "Какой гарантийный срок на оборудование?", charmap.KOI8R},
		{"prices-utf8.csv", prices, "Сколько стоит саморез?", unicode.UTF8},
		{"prices-cp1251.csv", prices, "Сколько стоит саморез?", charmap.Windows1251},
		{"kunder-cp1252.csv", "Navn;By\r\nSøren;Ålborg\r\nJørgen;Århus\r\nBjørn;Køge\r\n", "Jørgen Århus", charmap.Windows1252},
		{"artikel-cp1252.csv", "Artikel;Größe;Händler\r\nTürgriff;klein;Müller\r\nGehäuse;mittel;Jäger\r\n", "Türgriff Müller", charmap.Windows1252},
	} {
		data, err := f.enc.NewEncoder().Bytes([]byte(f.text))
		if err != nil {
			t.Fatal(err)
		}
		dataset := createRESTDataset(t, apiObject{"parse_type": 1, "parser_id": "general"})
		id := dataset["id"].(string)
		files := []documentUpload{{Name: f.name, Content: data}}
		for i, o := range others {
			files = append(files, documentUpload{Name: fmt.Sprintf("other_%02d.txt", i), Content: []byte(o)})
		}
		var ids []string
		target := ""
		for _, d := range uploadRESTDocuments(t, TestConfig, id, files) {
			doc := object(t, d)
			ids = append(ids, doc["id"].(string))
			if doc["name"] == f.name {
				target = doc["id"].(string)
			}
		}
		restOK(t, restCall(t, TestConfig, http.MethodPost, documentRESTPath(id)+"/parse", apiObject{"document_ids": ids}, nil))
		waitRESTDocumentStatus(t, id, ids, "COMPLETED")
		time.Sleep(3 * time.Second)
		_, found := retrievalChunks(t, restCall(t, TestConfig, http.MethodPost, "/retrieval", apiObject{"dataset_ids": []string{id}, "question": f.question, "include_knowledge_compilation": false}, nil))
		place := "not returned"
		for i, c := range found {
			if c["document_id"] == target {
				place = fmt.Sprintf("place %d of %d, term_similarity %.2f", i+1, len(found), c["term_similarity"])
				break
			}
		}
		chunks := object(t, restOK(t, restCall(t, TestConfig, http.MethodGet, documentRESTPath(id)+"/"+target+"/chunks", nil, nil))["data"])
		text := ""
		for _, c := range array(t, chunks["chunks"]) {
			text += object(t, c)["content"].(string) + " "
		}
		r := []rune(text)
		fmt.Printf("DEMO %-20s COMPLETED | %q -> %s (%d chunks returned) | stored: %q\n", f.name, f.question, place, len(found), string(r[:min(len(r), 150)]))
	}
}
