package crm

import (
 "context"
 "time"
 "cloud.google.com/go/firestore"
 "google.golang.org/grpc/codes"
 "google.golang.org/grpc/status"
)

func SetSiteLeadStatus(ctx context.Context, db *firestore.Client, collection, id, value string) error {
 lead:=db.Collection(collection).Doc(id)
 job:=db.Collection("crm_jobs").Doc(digest("liikkuva:"+id))
 return db.RunTransaction(ctx,func(ctx context.Context,tx *firestore.Transaction)error{
  d,err:=tx.Get(job)
  if err!=nil && status.Code(err)!=codes.NotFound{return err}
  now:=time.Now().UTC()
  if err==nil {
   var j Job
   if err=d.DataTo(&j);err!=nil{return err}
   if j.SiteClientStatus!=value || (value=="completed" && j.Status!="closed") {
    switch value {
    case "completed","cancelled","spam":
     outcome:="success"
     if value=="cancelled"{outcome="client_cancelled"}
     if value=="spam"{outcome="spam"}
     work:=j.Report.Work
     if work==""{work="Результат подтверждён в админке сайта"}
     j,err=Apply(j,Action{Kind:"complete",Outcome:outcome,Revision:j.Revision,Text:work},User{ID:"site-admin",Role:"owner",Active:true},now)
     if err!=nil{return err}
     if err=removeCompletedBooking(ctx,tx,&Server{DB:db},j.ID,j.Mechanic);err!=nil{return err}
    default:
     j.Revision++
     j.Updated=now
    }
    j.SiteClientStatus=value
    if err=tx.Set(job,j);err!=nil{return err}
    if err=tx.Create(job.Collection("events").NewDoc(),Event{Actor:"site-admin",Type:"site_status",Text:value,Revision:j.Revision,At:now});err!=nil{return err}
   }
  }
  return tx.Update(lead,[]firestore.Update{{Path:"client_status",Value:value},{Path:"updated_at",Value:now}})
 })
}

func SiteSheetProjection(ctx context.Context,db *firestore.Client,id string)(Job,*int64,*int64,error){
 var j Job
 key:=digest("liikkuva:"+id)
 d,err:=db.Collection("crm_jobs").Doc(key).Get(ctx)
 if err!=nil{return j,nil,nil,err}
 if err=d.DataTo(&j);err!=nil{return j,nil,nil,err}
 d,err=db.Collection("crm_ledgers").Doc(key).Get(ctx)
 if status.Code(err)==codes.NotFound{return j,nil,nil,nil}
 if err!=nil{return j,nil,nil,err}
 l:=newLedger(j)
 if err=readStoredLedger(d,&l);err!=nil{return j,nil,nil,err}
 totals:=ledgerTotals(l,time.Now().In(Helsinki).Format("2006-01-02"))
 net:=totals.Received-totals.Refunded
 owner := totals.Earned["owner"]
 return j,&net,&owner,nil
}
