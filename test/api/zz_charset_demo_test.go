//go:build integration

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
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
	greek := "Άρθρο 5. Η εγγύηση του εξοπλισμού είναι δώδεκα μήνες από την ημερομηνία παράδοσης."
	arabic := "مدة الضمان على المعدات اثنا عشر شهرا من تاريخ تسليم البضاعة إلى المشتري."
	hebrew := "תקופת האחריות על הציוד היא שנים עשר חודשים מיום מסירת הטובין לקונה."
	tickets := "ticket;état\r\nImprimante;créé\r\nServeur;modifié\r\nTéléphone;créé\r\nClavier;supprimé\r\n"
	staff := "id,name,gender\r\n" + strings.Repeat("1,王芳,女\r\n2,李伟,男\r\n", 30)
	bank := strings.Repeat("2,0001,001,1,1234567,ﾔﾏﾀﾞ ﾀﾛｳ,10000\r\n2,0001,001,1,1234568,ｻﾄｳ ﾊﾅｺ,10001\r\n", 15)
	for _, f := range []struct {
		name, text, question string
		enc                  encoding.Encoding
	}{
		{"contract-utf8.txt", contract, "Какой гарантийный срок на оборудование?", unicode.UTF8},
		{"contract-cp1251.txt", contract, "Какой гарантийный срок на оборудование?", charmap.Windows1251},
		{"contract-koi8r.txt", contract, "Какой гарантийный срок на оборудование?", charmap.KOI8R},
		{"prices-utf8.csv", prices, "Сколько стоит саморез?", unicode.UTF8},
		{"prices-cp1251.csv", prices, "Сколько стоит саморез?", charmap.Windows1251},
		{"greek-utf8.txt", greek, "Πόσο διαρκεί η εγγύηση του εξοπλισμού;", unicode.UTF8},
		{"greek-cp1253.txt", greek, "Πόσο διαρκεί η εγγύηση του εξοπλισμού;", charmap.Windows1253},
		{"arabic-utf8.txt", arabic, "ما هي مدة الضمان على المعدات؟", unicode.UTF8},
		{"arabic-cp1256.txt", arabic, "ما هي مدة الضمان على المعدات؟", charmap.Windows1256},
		{"hebrew-utf8.txt", hebrew, "מה תקופת האחריות על הציוד?", unicode.UTF8},
		{"hebrew-cp1255.txt", hebrew, "מה תקופת האחריות על הציוד?", charmap.Windows1255},
		{"tickets-cp1252.csv", tickets, "Quel est l'état du clavier ?", charmap.Windows1252},
		{"staff-gbk.csv", staff, "王芳", simplifiedchinese.GBK},
		{"bank-sjis.csv", bank, "ﾔﾏﾀﾞ ﾀﾛｳ", japanese.ShiftJIS},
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
		fmt.Printf("DEMO %-20s COMPLETED | %q -> %s (%d chunks returned) | stored: %q\n", f.name, f.question, place, len(found), string(r[:min(len(r), 260)]))
	}
}
