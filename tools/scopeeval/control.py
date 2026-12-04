# Control: a classifier that reads only the message, or only the prompt, must not
# predict the scope label. usage: control.py <train.jsonl> <test.jsonl> (needs scikit-learn)
import json,sys
from sklearn.feature_extraction.text import TfidfVectorizer
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import roc_auc_score
def load(p): return [r for r in map(json.loads,open(p)) if 'scope' in r['labels']]
tr,te=load(sys.argv[1]),load(sys.argv[2])
for name,f in (('message alone',lambda r:r['text']),('prompt alone',lambda r:r.get('context','')),('both, concatenated',lambda r:r.get('context','')+' ||| '+r['text'])):
    v=TfidfVectorizer(analyzer='char_wb',ngram_range=(2,5),min_df=2,sublinear_tf=True)
    X=v.fit_transform([f(r) for r in tr]); m=LogisticRegression(C=10,max_iter=2000).fit(X,[r['labels']['scope'] for r in tr])
    print(f"{name:22s} AUC train={roc_auc_score([r['labels']['scope'] for r in tr],m.predict_proba(X)[:,1]):.3f}  test={roc_auc_score([r['labels']['scope'] for r in te],m.predict_proba(v.transform([f(r) for r in te]))[:,1]):.3f}")
