package main

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "html/template"
 "net/http"
 "regexp"
 "strconv"
 "strings"
 "time"

 "cloud.google.com/go/firestore"
 "google.golang.org/grpc/codes"
 "google.golang.org/grpc/status"
)

// Templates are built into the binary so printed cards need no external assets.
var giftPage = template.Must(template.New("gift").Parse(giftHTML))
var giftCode = regexp.MustCompile("^[A-F0-9]{32}$")
var giftJob = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")
var giftPrice = regexp.MustCompile("^[0-9]{1,3}([.,][0-9]{1,2})?$")
var errGiftMismatch = errors.New("gift transaction conflict")

type giftRecord struct {
 Code string
 Value int64
 Balance int64
 Created time.Time
}
func giftEuros(cents int64) string { return fmt.Sprintf("%d,%02d €", cents/100,cents%100) }
func giftCents(raw string) (int64,bool) {
 if !giftPrice.MatchString(raw) { return 0,false }
 whole,frac,_:=strings.Cut(strings.ReplaceAll(raw,",","."),".")
 euros,_:=strconv.ParseInt(whole,10,64)
 cents,_:=strconv.ParseInt((frac+"00")[:2],10,64)
 n:=euros*100+cents
 return n,n>0 && n<=50000
}
func giftCards(cfg Config, admin bool) http.HandlerFunc {
 return func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","private, no-store")
  w.Header().Set("Referrer-Policy","no-referrer")
  if admin && !isAdminAuthenticated(cfg,r){http.Redirect(w,r,"/admin/login",303);return}
  v:=map[string]any{"Admin":admin,"CSRF":accessCSRF(r)}
  render:=func(code int){w.Header().Set("Content-Type","text/html; charset=utf-8");w.WriteHeader(code);giftPage.Execute(w,v)}
  if r.Method=="GET"{render(200);return}
  if r.Method!="POST"{w.WriteHeader(405);return}
  r.Body=http.MaxBytesReader(w,r.Body,8192)
  if r.ParseForm()!=nil {http.Error(w,"Invalid request",400);return}
  action:=r.PostForm.Get("action")
  code:=strings.ToUpper(strings.TrimSpace(r.PostForm.Get("code")))
  if !(admin && action=="issue") && !giftCode.MatchString(code){v["Error"]="Tarkista lahjakortin koodi.";render(400);return}
  db,err:=newFirestoreClient(r.Context(),cfg)
  if err!=nil{http.Error(w,"Storage unavailable",503);return}
  defer db.Close()
  cards:=db.Collection("liikkuva_gift_cards")
  var card giftRecord
  switch {
  case admin && action=="issue":
   amount,_:=strconv.ParseInt(r.PostForm.Get("amount"),10,64)
   ref:=strings.TrimSpace(r.PostForm.Get("payment"))
   if (amount!=100 && amount!=200 && amount!=500)||len(ref)<1||len(ref)>160{http.Error(w,"Проверьте номинал и номер платежа",400);return}
   payment:=db.Collection("liikkuva_gift_payments").Doc(fmt.Sprintf("%x",sha256.Sum256([]byte(ref))))
   var secret [16]byte
   if _,err=rand.Read(secret[:]);err!=nil{http.Error(w,"Generation failed",500);return}
   code=strings.ToUpper(hex.EncodeToString(secret[:]))
   err=db.RunTransaction(r.Context(),func(ctx context.Context,tx *firestore.Transaction)error{
    doc,e:=tx.Get(payment)
    if e==nil {
     value,e:=doc.DataAt("code");if e!=nil{return e}
     key,ok:=value.(string);if !ok{return errGiftMismatch}
     d,e:=tx.Get(cards.Doc(key));if e!=nil{return e}
     if e=d.DataTo(&card);e!=nil{return e}
     if card.Value!=amount*100{return errGiftMismatch};return nil
    }
    if status.Code(e)!=codes.NotFound{return e}
    card=giftRecord{code,amount*100,amount*100,time.Now().UTC()}
    if e=tx.Create(cards.Doc(code),card);e!=nil{return e}
    return tx.Create(payment,map[string]any{"code":code,"reference":ref})
   })
  case admin && action=="redeem":
   job:=strings.TrimSpace(r.PostForm.Get("job"))
   amount,ok:=giftCents(r.PostForm.Get("used"))
   if !giftJob.MatchString(job)||!ok{http.Error(w,"Проверьте ID заказа и сумму",400);return}
   target:=cards.Doc(code)
   receipt:=target.Collection("uses").Doc(job)
   err=db.RunTransaction(r.Context(),func(ctx context.Context,tx *firestore.Transaction)error{
    d,e:=tx.Get(target);if e!=nil{return e};if e=d.DataTo(&card);e!=nil{return e}
    j,e:=tx.Get(db.Collection("crm_jobs").Doc(job));if e!=nil{return e}
    var owner struct{Brand string};if e=j.DataTo(&owner);e!=nil{return e};if owner.Brand!="liikkuva"{return errGiftMismatch}
    prev,e:=tx.Get(receipt);if e==nil{n,e:=prev.DataAt("cents");if e!=nil{return e};if n!=amount{return errGiftMismatch};return nil}
    if status.Code(e)!=codes.NotFound{return e}
    if amount>card.Balance{return errGiftMismatch}
    card.Balance-=amount
    if e=tx.Update(target,[]firestore.Update{{Path:"Balance",Value:card.Balance}});e!=nil{return e}
    if e=tx.Create(j.Ref.Collection("events").NewDoc(),map[string]any{"Actor":"site-admin","Type":"gift_card","Text":"Подарочная карта: "+giftEuros(amount),"At":time.Now().UTC()});e!=nil{return e}
    return tx.Create(receipt,map[string]any{"cents":amount,"job":job,"at":time.Now().UTC()})
   })
  case action=="lookup":
   var d *firestore.DocumentSnapshot
   d,err=cards.Doc(code).Get(r.Context());if err==nil{err=d.DataTo(&card)}
  default:http.Error(w,"Invalid action",400);return
  }
  if err!=nil{
   if status.Code(err)==codes.NotFound{v["Error"]="Korttia tai tilausta ei löytynyt.";render(404);return}
   if errors.Is(err,errGiftMismatch){v["Error"]="Проверьте остаток, заказ и сумму предыдущей операции.";render(409);return}
   http.Error(w,"Storage unavailable",503);return
  }
  v["Code"]=card.Code;v["Value"]=giftEuros(card.Value);v["Balance"]=giftEuros(card.Balance);render(200)
 }
}
const giftHTML = `<!doctype html><html lang="fi"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Lahjakortti | Liikkuva autokorjaamo</title>
<style>*{box-sizing:border-box}body{margin:0;background:#f4f5f2;color:#23372b;font:17px/1.55 system-ui}main{max-width:840px;margin:auto;padding:32px 18px}a{color:inherit}section{margin:20px 0;padding:clamp(20px,4vw,36px);background:white;border-radius:16px}h1,h2,p{margin:0 0 .7em}label{display:grid;margin:10px 0}input,select,button{padding:10px;font:inherit;border:1px solid #6c8072;border-radius:8px}button{background:#ff821f;color:#17241b;cursor:pointer;font-weight:650}.card{background:#23372b;color:white;border-top:7px solid #f97315}.card strong{font-size:2.4rem}.card code{display:block;overflow-wrap:anywhere}li{margin:10px 0}@media print{body{background:white}main>*:not(.card){display:none}.card{color:black;background:white;border:2px solid black}}</style>
<main><a href="/">Liikkuva autokorjaamo</a><h1>Lahjakortti auton huoltoon</h1>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
{{if .Code}}<section class="card"><p>Liikkuva autokorjaamo · Lahjakortti</p><strong>{{.Value}}</strong><p>Saldo: {{.Balance}}</p><code>{{.Code}}</code><p>Varaa aika: liikkuvakorjaamo.fi/lahjakortti · service@liikkuvakorjaamo.fi</p></section>{{end}}
{{if .Admin}}<section lang="ru"><h2>Выдать оплаченную карту</h2><form method="post"><input type="hidden" name="access_csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="issue"><label>Номер подтверждённого платежа (одна карта на платёж)<input required maxlength="160" name="payment"></label><label>Номинал<select name="amount"><option>100</option><option>200</option><option>500</option></select></label><button>Выдать карту</button></form></section>
<section lang="ru"><h2>Списать за выполненную работу</h2><form method="post"><input type="hidden" name="access_csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="redeem"><label>Код карты<input required name="code"></label><label>ID заказа Liikkuva из CRM<input required name="job"></label><label>Сумма в евро<input required inputmode="decimal" name="used"></label><button>Подтвердить списание</button></form></section>{{else}}
<section><p>Anna lahjaksi mekaanikon käynti tai apua korjauskuluihin. Valitse lahjakortin arvo:</p><ul><li><b>100 € · Käynti ja vianmääritys</b><br>Mekaanikko tulee auton luo. Käynti ja vianmääritys alkaen 100 €.</li><li><b>200 € · Käynti ja pieni korjaus</b><br>Esimerkiksi pienen vian korjaus auton luona. Varmistamme työn laajuuden etukäteen.</li><li><b>500 € · Kytkinremontti korjaamollamme</b><br>500 € käytettäväksi kytkinremonttiin. Tarkka hinta riippuu automallista, varaosista ja työstä.</li></ul>
<p>Sovimme kokonaishinnan ja mahdollisen lisämaksun ennen työtä. Käyttämätön saldo jää kortille seuraavaa käyntiä varten.</p>
<a href="mailto:service@liikkuvakorjaamo.fi?subject=Lahjakortin%20tilaus&amp;body=Lahjakortin%20arvo%3A%20">Tilaa lahjakortti sähköpostilla</a><p>Ilmoita haluamasi summa. Saat maksuohjeet ja maksun vahvistuksen jälkeen sähköisen kortin.</p></section>
<section><h2>Käytä lahjakortti</h2><p>Varaa aika ja mainitse lahjakortista pyynnössäsi. Näytä kortin koodi mekaanikolle työn yhteydessä.</p><a href="/#lead-form">Varaa mekaanikko</a></section>{{end}}
<section><h2>Tarkista saldo</h2><form method="post"><input type="hidden" name="access_csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="lookup"><label>Lahjakortin koodi<input name="code" required autocomplete="off" spellcheck="false"></label><button>Näytä lahjakortti</button></form></section></main></html>`
