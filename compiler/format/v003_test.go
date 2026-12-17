package format

import "testing"

const propagatedRange = `fn count() -> Option[i64] {
    for i in start()? .. 3 {}
    return Some(0)
}
`

func TestV003Format(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"16.2 propagation before a range", propagatedRange, `fn count() -> Option[i64] {
    for i in start()? ..3 {}
    return Some(0)
}
`},
		{"declarations", `//before union
union    //union name follows
Shape{ //body
//before payload
Circle ( //payload type follows
Result [Option [ //element follows
//before element type
f32], //error follows
//before error
Problem]) //end payload
//before no payload
Nothing //end case
//before union close
} //end union
//before distinct
type //type name follows
Meters = //base clause follows
distinct //base type follows
 f32 //end type
//before extern
extern //symbol follows
"InitWindow" fn //function name follows
init_window (width : i32, height : i32, //end parameters
//before parameter close
) -> //result follows
i32 //end extern
//eof
`, `// before union
union  // union name follows
    Shape {  // body
    // before payload
    Circle(  // payload type follows
        Result[Option[  // element follows
        // before element type
        f32],  // error follows
        // before error
        Problem])  // end payload
    // before no payload
    Nothing  // end case
    // before union close
}  // end union

// before distinct
type  // type name follows
    Meters =  // base clause follows
    distinct  // base type follows
    f32  // end type

// before extern
extern  // symbol follows
    "InitWindow" fn  // function name follows
    init_window(
        width: i32,
        height: i32,  // end parameters
        // before parameter close
    ) ->  // result follows
    i32  // end extern
// eof
`},
		{"statements and expressions", `fn main ( ){
//before match
match //before operand
Shape .  // before case name
Circle ( key (1,), tag, // after tag
//before a case argument
label, //after label
//before case close
) ?{ //before first arm
//before pattern
Shape . //case follows
Circle ( //binding follows
//before binding
r) { //arm body
//before defer
defer //call follows
print ( //arg follows
//before arg
r, //after arg
//before call close
) //end defer
let value = lookup (r) ? //after ?
let radius = (lookup(r) ?) . radius //after grouped ?
       //before arm close
} //after arm
//before second arm
Shape . Nothing { //comment-only body
//before empty close
} //after second arm
//before match close
} //after match
if Shape . Nothing { }
for Shape . Circle(0,) {}
let c = Shape . None ( )
let d = Shape . None
}
`, `fn main() {
    // before match
    match  // before operand
        Shape.  // before case name
        Circle(
            key(1),
            tag,  // after tag
            // before a case argument
            label,  // after label
            // before case close
        )? {  // before first arm
        // before pattern
        Shape.  // case follows
            Circle(  // binding follows
            // before binding
            r) {  // arm body
            // before defer
            defer  // call follows
                print(  // arg follows
                    // before arg
                    r,  // after arg
                    // before call close
                )  // end defer
            let value = lookup(r)?  // after ?
            let radius = (lookup(r)?).radius  // after grouped ?
            // before arm close
        }  // after arm
        // before second arm
        Shape.Nothing {  // comment-only body
            // before empty close
        }  // after second arm
        // before match close
    }  // after match
    if Shape.Nothing {}
    for Shape.Circle(0) {}
    let c = Shape.None()
    let d = Shape.None
}
`},
		{"empty and comment-only bodies", `union Empty {
} //joined
union Comments{
 //kept
} //split
fn main(){
match x {
}
match y {
 //kept here
}
match z {
None {
} //joined
Some (v) { //kept inside
} //split
}
}
`, `union Empty {}  // joined

union Comments {
    // kept
}  // split

fn main() {
    match x {}
    match y {
        // kept here
    }
    match z {
        None {}  // joined
        Some(v) {  // kept inside
        }  // split
    }
}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, d := Format([]byte(tc.source))
			if d != nil || string(out) != tc.want {
				t.Fatalf("Format returned %v and:\n%s\nwant:\n%s", d, out, tc.want)
			}
			checkFormat(t, []byte(tc.source))
		})
	}
}
