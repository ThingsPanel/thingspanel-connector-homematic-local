import copy,unittest
from ready_gate import epoch_ns,scope_restart_valid,expected_digest,state_valid,ready
from mqtt_suback_observer import Observer
from test_observer import sub,ack

before={'network':'n','plugin':{'id':'p','ip':'172.31.219.241','veth':'veth123','ifindex':22,'started_at':'2026-12-28T12:00:00.1Z'},'broker_owner':{'id':'b','ip':'172.31.219.242','started_at':'2026-12-28T12:00:00.2Z'},'mosquitto':{'id':'m1','started_at':'2026-12-28T12:00:00.3Z'}}
after=copy.deepcopy(before)
after['broker_owner']['started_at']='2026-12-28T12:00:05.123456789Z'
after['mosquitto']={'id':'m2','started_at':'2026-12-28T12:00:06.987654321Z'}
number='svc-'+'a'*32
threshold=epoch_ns(after['mosquitto']['started_at'])
class ReadyGateTests(unittest.TestCase):
    def test_epoch_ns_exact(self):
        self.assertEqual(epoch_ns('2026-12-28T12:00:06.987654321Z')%10**9,987654321)
    def test_exact_scope_restart_and_route(self):
        self.assertTrue(scope_restart_valid(before,after))
        for path,value in [(('network',),'other'),(('plugin','veth'),'veth456'),(('plugin','ifindex'),23),(('plugin','id'),'p2'),(('plugin','ip'),'172.31.219.243'),(('broker_owner','ip'),'172.31.219.244'),(('broker_owner','id'),'b2'),(('broker_owner','started_at'),before['broker_owner']['started_at']),(('mosquitto','id'),'m1'),(('mosquitto','started_at'),before['mosquitto']['started_at'])]:
            bad=copy.deepcopy(after);node=bad
            for part in path[:-1]:node=node[part]
            node[path[-1]]=value
            self.assertFalse(scope_restart_valid(before,bad),path)
    def fixture(self,syn,grant):
        o=Observer();o.packet(12000,'client',100,2,b'',received_ns=syn);o.packet(12000,'broker',500,18,b'',received_ns=syn+1)
        o.packet(12000,'client',101,16,sub(),received_ns=syn+2)
        o.packet(12000,'broker',501,16,ack(),received_ns=grant)
        return o.state()
    def test_stale_connection_late_grant_not_ready(self):
        self.assertFalse(ready(self.fixture(threshold-100,threshold+10),number,after))
        self.assertFalse(ready(self.fixture(threshold-100,threshold-10),number,after))
        self.assertTrue(ready(self.fixture(threshold,threshold+10),number,after))
    def test_wrong_filter_and_malformed_state(self):
        d=self.fixture(threshold,threshold+10)
        self.assertTrue(state_valid(d))
        self.assertFalse(ready(d,'svc-'+'b'*32,after))
        bad=copy.deepcopy(d);bad['grant_sha256'].append(expected_digest(number))
        self.assertFalse(ready(bad,number,after))
        bad=copy.deepcopy(d);bad['grant_epoch_ns'][expected_digest(number)]['grant']=threshold-1
        self.assertFalse(ready(bad,number,after))
