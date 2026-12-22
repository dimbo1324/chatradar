package text

import "strings"

func set(words string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		m[w] = true
	}
	return m
}

var stopRussian = set(`
а без более больше будет будто бы был была были было быть в вам вас ваш весь во вообще вот все всё всего всем всех вы
где да даже два для до добрый друзья другой его ее её ей если есть еще ещё же за здравствуйте здесь знает и из или им
именно иногда их к как какая какие какой когда кого коллеги который которая которые которые кому кто ли лишь лучше
между меня мне много может можно мой мы на надо наш не него нее неё нет ни нибудь никогда ним них ничего но ну нужно о
об один он она они опять от очень перед по под подскажите пожалуйста после потом потому почему привет при про просто
раз с сам свой себя сегодня сейчас со совсем спасибо так такая такие также такой там тебя тем теперь то тогда того тоже
только том тот три тут ты у уже хорошо хоть хотя чего чей чем через что чтоб чтобы чуть эта эти это этого этой этом
этот эту я
`)

var stopEnglish = set(`
a about after all also am an and any are as at be because been before being but by can could did do does doing for from
get got had has have he her here him his how i if in into is it its just know like me more most my no not now of on one
only or other our out over please she should so some such than thank thanks that the their them then there these they
this those to too up us very was we were what when where which who why will with would you your
`)

var stopSpanish = set(`
a al algo alguien alguna alguno ante antes aquí así aunque bien buenas buenos cada como cómo con cual cuál cuando cuándo
de del desde donde dónde dos el él ella ellos en entre era es esa ese eso esta está están estar este esto fue gracias ha
hace hacer hasta hay hola la las le les lo los más me mi mis muy nada ni no nos o otra otro para pero poco por porque
puede qué que quien quién se ser si sí sin sobre solo son su sus también tan te tiene todo todos tu un una uno unos y ya
yo
`)
