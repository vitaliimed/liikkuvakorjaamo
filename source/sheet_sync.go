package main

import (
 "crypto/subtle"
 "encoding/json"
 "net/http"
 "os"
 "strings"
 "context"
 "cloud.google.com/go/firestore"
 "google.golang.org/grpc/codes"
 "google.golang.org/grpc/status"
 "liikkuvakorjaamo.fi/landing/crm"
)

// A separately provisioned credential lets the spreadsheet pull Liikkuva site
// submissions only. The public web app token cannot read customer records.
func sheetSync(cfg Config) http.HandlerFunc {
 return func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store")
  key:=os.Getenv("LIIKKUVA_SHEETS_READ_KEY")
  if r.Method!="POST" || len(key)<32 || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Liikkuva-Sheets-Key")),[]byte(key))!=1 {http.Error(w,"Forbidden",403);return}
  var q struct{Cursor string; Ack []string}
  if json.NewDecoder(http.MaxBytesReader(w,r.Body,8192)).Decode(&q)!=nil || len(q.Ack)>20 || len(q.Cursor)>128 || strings.Contains(q.Cursor,"/"){http.Error(w,"Invalid request",400);return}
  db,err:=newFirestoreClient(r.Context(),cfg);if err!=nil{http.Error(w,"Storage unavailable",503);return};defer db.Close()
  col:=db.Collection(cfg.FirestoreLeadsCollection)
  if len(q.Ack)>0 {
   batch:=db.Batch()
   for _,id:=range q.Ack {if id=="" || len(id)>128 || strings.Contains(id,"/"){http.Error(w,"Invalid ID",400);return};batch.Update(col.Doc(id),[]firestore.Update{{Path:"sheets_status",Value:"success"}})}
   if _,err=batch.Commit(r.Context());err!=nil {http.Error(w,"Receipt failed",503);return}
   writeJSON(w,200,map[string]bool{"ok":true});return
  }
  query:=col.OrderBy(firestore.DocumentID,firestore.Asc).Limit(20)
  if q.Cursor!=""{query=query.StartAfter(q.Cursor)}
  docs,err:=query.Documents(r.Context()).GetAll();if err!=nil{http.Error(w,"Read failed",503);return}
  rows:=[]map[string]any{}
  cursor:=""
  for _,d:=range docs{
    var rec LeadRecord
    if err=d.DataTo(&rec);err!=nil{http.Error(w,"Invalid record",503);return}
    if rec.Lead.Site!=liikkuvaDomain{continue}
    state,money,owner,err:=sheetState(r.Context(),db,d.Ref.ID,rec.ClientStatus)
    if err!=nil{http.Error(w,"CRM unavailable",503);return}
    rec.Lead.ScriptToken="";rec.Lead.IP=""
    rows=append(rows,map[string]any{"id":d.Ref.ID,"lead":rec.Lead,"state":state,"received":money,"owner_earned":owner,"ack":rec.SheetsStatus!="success"})
  }
  if len(docs)==20{cursor=docs[len(docs)-1].Ref.ID}
  writeJSON(w,200,map[string]any{"rows":rows,"cursor":cursor})
 }
}
func sheetState(ctx context.Context,db *firestore.Client,id,siteStatus string)(string,*int64,*int64,error){
 j,money,owner,err:=crm.SiteSheetProjection(ctx,db,id)
 if err!=nil && status.Code(err)!=codes.NotFound{return "",nil,nil,err}
 state:="Новая"
 if siteStatus!="" && siteStatus!="new"{state="В процессе"}
 switch siteStatus{case "completed":state="Успешная";case "cancelled":state="Отказ";case "spam":state="Спам"}
 if j.Outcome=="spam"{state="Спам"} else if j.Status=="closed" && (j.Outcome=="success" || j.Outcome==""){state="Успешная"} else if j.Outcome=="client_cancelled" || j.Outcome=="failed" || j.Status=="cancelled"{state="Отказ"} else if j.Status!="" && j.Status!="new" && state=="Новая"{state="В процессе"}
 return state,money,owner,nil
}
